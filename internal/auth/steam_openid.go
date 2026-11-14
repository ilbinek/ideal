package auth

import (
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"arma3modmanager/internal/database"
)

const (
	// steamOPEndpoint is Steam's OpenID endpoint: where the browser is sent to
	// sign in, and the provider an accepted answer must name.
	steamOPEndpoint = "https://steamcommunity.com/openid/login"

	openIDNamespace   = "http://specs.openid.net/auth/2.0"
	steamCallbackPath = "/api/auth/steam/callback"

	// loginTTL is how long a started Steam sign-in may take to come back.
	loginTTL = 10 * time.Minute
	// maxPendingLogins bounds the memory an unauthenticated caller can make the
	// start handler use. When full, the oldest pending sign-in is dropped.
	maxPendingLogins = 10000
	// maxSteamReply caps how much of Steam's verification answer is read.
	maxSteamReply = 4096
)

// steamCheckURL is where an answer is verified. Tests point it at a stub.
var steamCheckURL = steamOPEndpoint

var steamIDFromClaimed = regexp.MustCompile(`^https://steamcommunity\.com/openid/id/(7656119\d{10})$`)

// signedByOpenID are the fields that must be covered by Steam's signature for an
// answer to be trusted. They are everything the checks below rely on.
var signedByOpenID = []string{"op_endpoint", "claimed_id", "identity", "return_to", "response_nonce", "assoc_handle"}

var openIDFieldName = regexp.MustCompile(`^[a-z0-9_.]{1,64}$`)

// steamCheckClient verifies answers with Steam. It does not follow redirects:
// the verdict must come from the endpoint that was asked.
var steamCheckClient = &http.Client{
	Timeout: 10 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

// pendingLogin is a Steam sign-in that was started and has not come back yet.
type pendingLogin struct {
	origin  string // the site address the sign-in was started for
	expires time.Time
}

var pendingLogins = struct {
	sync.Mutex
	m map[string]pendingLogin
}{m: make(map[string]pendingLogin)}

// rememberLogin records a started sign-in so its answer can be accepted once.
func rememberLogin(nonce, origin string) {
	now := time.Now()
	pendingLogins.Lock()
	defer pendingLogins.Unlock()
	if len(pendingLogins.m) >= maxPendingLogins {
		for k, v := range pendingLogins.m {
			if now.After(v.expires) {
				delete(pendingLogins.m, k)
			}
		}
	}
	if len(pendingLogins.m) >= maxPendingLogins {
		oldest, oldestAt := "", time.Time{}
		for k, v := range pendingLogins.m {
			if oldest == "" || v.expires.Before(oldestAt) {
				oldest, oldestAt = k, v.expires
			}
		}
		delete(pendingLogins.m, oldest)
	}
	pendingLogins.m[nonce] = pendingLogin{origin: origin, expires: now.Add(loginTTL)}
}

// takeLogin returns the site address a sign-in was started for and forgets it,
// so the same answer cannot be presented twice.
func takeLogin(nonce string) (origin string, ok bool) {
	pendingLogins.Lock()
	defer pendingLogins.Unlock()
	p, found := pendingLogins.m[nonce]
	if !found {
		return "", false
	}
	delete(pendingLogins.m, nonce)
	if time.Now().After(p.expires) {
		return "", false
	}
	return p.origin, true
}

func generateNonce() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	// Unpadded, so the value survives a round trip through Steam unchanged.
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// PublicBaseURL returns the address this request seems to have been made to,
// from its Host and X-Forwarded-* headers. Whoever sends the request controls
// those, so the result is never trusted on its own: Steam sign-in only uses it
// to pick one of the site addresses a full admin configured.
func PublicBaseURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	host := r.Host
	if fwd := r.Header.Get("X-Forwarded-Host"); fwd != "" {
		host = strings.Split(fwd, ",")[0]
		host = strings.TrimSpace(host)
	}
	return scheme + "://" + host
}

// configuredOrigin returns the configured site address this request was made
// to. configured is false when no site address is set at all.
func configuredOrigin(r *http.Request) (origin string, configured, matched bool) {
	urls, err := database.GetSiteURLs()
	if err != nil || len(urls) == 0 {
		return "", false, false
	}
	requested, err := NormalizeSiteURL(PublicBaseURL(r))
	if err != nil {
		return "", true, false
	}
	for _, u := range urls {
		if u == requested {
			return u, true, true
		}
	}
	return "", true, false
}

func steamReturnTo(origin, nonce string) string {
	return origin + steamCallbackPath + "?nonce=" + url.QueryEscape(nonce)
}

func setNonceCookie(w http.ResponseWriter, value string, secure bool, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     NonceCookieName,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
		MaxAge:   maxAge,
	})
}

// SteamOpenIDStartHandler redirects the browser to Steam OpenID.
//
// The realm and return address sent to Steam come from a site address a full
// admin configured, never from the request's own headers. Otherwise anyone
// could start a sign-in "for" a site of their choosing and have this server
// accept the answer Steam gave to that other site.
func SteamOpenIDStartHandler(w http.ResponseWriter, r *http.Request) {
	origin, configured, matched := configuredOrigin(r)
	if !configured {
		http.Redirect(w, r, "/login?error=steam_not_configured", http.StatusFound)
		return
	}
	if !matched {
		// The usual cause is a reverse proxy that does not pass the original scheme
		// or host on, so say what arrived.
		log.Printf("[auth] Steam sign-in refused: the request arrived as %q, which is not one of the site addresses set in Settings. "+
			"Behind a reverse proxy, forward X-Forwarded-Proto and X-Forwarded-Host.", PublicBaseURL(r))
		http.Redirect(w, r, "/login?error=steam_wrong_address", http.StatusFound)
		return
	}

	nonce, err := generateNonce()
	if err != nil {
		http.Error(w, "failed to start Steam login", http.StatusInternalServerError)
		return
	}
	rememberLogin(nonce, origin)
	setNonceCookie(w, nonce, strings.HasPrefix(origin, "https://"), int(loginTTL.Seconds()))

	params := url.Values{}
	params.Set("openid.ns", openIDNamespace)
	params.Set("openid.mode", "checkid_setup")
	params.Set("openid.return_to", steamReturnTo(origin, nonce))
	params.Set("openid.realm", origin+"/")
	params.Set("openid.identity", openIDNamespace+"/identifier_select")
	params.Set("openid.claimed_id", openIDNamespace+"/identifier_select")

	http.Redirect(w, r, steamOPEndpoint+"?"+params.Encode(), http.StatusFound)
}

// SteamOpenIDCallbackHandler verifies Steam's assertion and creates a user session
// only for users that already exist in the database (invite-only).
func SteamOpenIDCallbackHandler(w http.ResponseWriter, r *http.Request) {
	// Parsed strictly: a malformed pair is an error, not something to skip.
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		http.Error(w, "invalid Steam login response", http.StatusBadRequest)
		return
	}
	nonceCookie, err := r.Cookie(NonceCookieName)
	if err != nil || nonceCookie.Value == "" {
		http.Error(w, "missing Steam login state", http.StatusBadRequest)
		return
	}
	if nonces := q["nonce"]; len(nonces) != 1 || nonces[0] != nonceCookie.Value {
		http.Error(w, "invalid Steam login state", http.StatusBadRequest)
		return
	}
	nonce := nonceCookie.Value

	setNonceCookie(w, "", cookieSecure(r), -1)

	// From here on the sign-in is used up, whatever the outcome.
	origin, ok := takeLogin(nonce)
	if !ok {
		log.Printf("[auth] Steam OpenID: sign-in state unknown, expired or already used")
		http.Redirect(w, r, "/login?error=steam_failed", http.StatusFound)
		return
	}

	if q.Get("openid.mode") == "cancel" {
		http.Redirect(w, r, "/login?error=steam_cancelled", http.StatusFound)
		return
	}

	steamID, err := verifySteamOpenID(q, steamReturnTo(origin, nonce))
	if err != nil {
		log.Printf("[auth] Steam OpenID verify failed: %v", err)
		http.Redirect(w, r, "/login?error=steam_failed", http.StatusFound)
		return
	}

	displayName, avatarURL := fetchSteamPersona(steamID)

	user, err := database.UpdateSteamUserLogin(steamID, displayName, avatarURL)
	if err == sql.ErrNoRows {
		http.Redirect(w, r, "/login?error=steam_unauthorized", http.StatusFound)
		return
	}
	if err != nil {
		log.Printf("[auth] update Steam user login: %v", err)
		http.Redirect(w, r, "/login?error=steam_failed", http.StatusFound)
		return
	}

	if err := CreateUserSession(w, r, user.ID); err != nil {
		log.Printf("[auth] create Steam session: %v", err)
		http.Redirect(w, r, "/login?error=steam_failed", http.StatusFound)
		return
	}

	http.Redirect(w, r, "/", http.StatusFound)
}

// verifySteamOpenID checks an answer from Steam and returns the SteamID64 it
// vouches for. expectedReturnTo is the return address this server generated for
// this sign-in.
//
// Steam will confirm any answer it issued, to whichever site asks. What makes an
// answer ours is the signed return address, so that is compared first, along
// with everything else the result depends on; only then is Steam asked whether
// the signature is genuine.
func verifySteamOpenID(q url.Values, expectedReturnTo string) (string, error) {
	for key, values := range q {
		if strings.HasPrefix(key, "openid.") && len(values) != 1 {
			return "", fmt.Errorf("%s was sent %d times", key, len(values))
		}
	}
	field := func(name string) string { return q.Get("openid." + name) }

	if field("ns") != openIDNamespace {
		return "", fmt.Errorf("unexpected openid.ns")
	}
	if field("mode") != "id_res" {
		return "", fmt.Errorf("unexpected openid.mode %q", field("mode"))
	}
	if field("op_endpoint") != steamOPEndpoint {
		return "", fmt.Errorf("answer is not from Steam's endpoint")
	}
	if field("return_to") != expectedReturnTo {
		return "", fmt.Errorf("answer was issued for a different return address")
	}
	claimedID := field("claimed_id")
	m := steamIDFromClaimed.FindStringSubmatch(claimedID)
	if len(m) != 2 {
		return "", fmt.Errorf("invalid claimed_id")
	}
	if field("identity") != claimedID {
		return "", fmt.Errorf("identity and claimed_id differ")
	}
	if field("sig") == "" || field("response_nonce") == "" || field("assoc_handle") == "" {
		return "", fmt.Errorf("answer is incomplete")
	}

	signed := strings.Split(field("signed"), ",")
	if len(signed) > 32 {
		return "", fmt.Errorf("too many signed fields")
	}
	covered := make(map[string]bool, len(signed))
	for _, name := range signed {
		if !openIDFieldName.MatchString(name) {
			return "", fmt.Errorf("invalid signed field name")
		}
		if _, present := q["openid."+name]; !present {
			return "", fmt.Errorf("signed field %s is missing", name)
		}
		covered[name] = true
	}
	for _, name := range signedByOpenID {
		if !covered[name] {
			return "", fmt.Errorf("%s is not covered by the signature", name)
		}
	}

	// Ask Steam about exactly the signed fields and nothing else that was sent.
	params := url.Values{}
	for name := range covered {
		params.Set("openid."+name, field(name))
	}
	params.Set("openid.ns", openIDNamespace)
	params.Set("openid.signed", field("signed"))
	params.Set("openid.sig", field("sig"))
	params.Set("openid.mode", "check_authentication")

	resp, err := steamCheckClient.PostForm(steamCheckURL, params)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("Steam answered HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSteamReply))
	if err != nil {
		return "", err
	}
	valid := false
	for _, line := range strings.Split(string(body), "\n") {
		key, value, found := strings.Cut(strings.TrimRight(line, "\r"), ":")
		if found && key == "is_valid" {
			if value != "true" {
				return "", fmt.Errorf("Steam did not validate assertion")
			}
			valid = true
		}
	}
	if !valid {
		return "", fmt.Errorf("Steam did not validate assertion")
	}
	return m[1], nil
}

func fetchSteamPersona(steamID string) (displayName, avatarURL string) {
	return FetchSteamPersona(steamID)
}

var (
	steamID64Re       = regexp.MustCompile(`^7656119\d{10}$`)
	steamProfileURLRe = regexp.MustCompile(`(?i)^https?://(?:www\.)?steamcommunity\.com/profiles/(7656119\d{10})(?:[/?#].*)?$`)
	steamVanityURLRe  = regexp.MustCompile(`(?i)^https?://(?:www\.)?steamcommunity\.com/id/([^/?#]+)(?:[/?#].*)?$`)
)

// ResolveSteamIdentifier accepts a SteamID64 or a steamcommunity.com profile/vanity URL
// and returns a validated SteamID64.
func ResolveSteamIdentifier(input string) (string, error) {
	input = strings.TrimSpace(input)
	if input == "" {
		return "", fmt.Errorf("steam identifier is required")
	}
	if steamID64Re.MatchString(input) {
		return input, nil
	}

	if m := steamProfileURLRe.FindStringSubmatch(input); len(m) == 2 {
		return m[1], nil
	}

	if m := steamVanityURLRe.FindStringSubmatch(input); len(m) == 2 {
		vanity := m[1]
		return resolveVanityURL(vanity)
	}

	return "", fmt.Errorf("expected SteamID64 or steamcommunity.com profile/vanity URL")
}

func resolveVanityURL(vanity string) (string, error) {
	cfg, err := database.GetConfig()
	if err != nil || cfg == nil || cfg.ApiKey == "" {
		return "", fmt.Errorf("Steam Web API key is required to resolve vanity URLs")
	}

	u := fmt.Sprintf(
		"https://api.steampowered.com/ISteamUser/ResolveVanityURL/v1/?key=%s&vanityurl=%s",
		url.QueryEscape(cfg.ApiKey), url.QueryEscape(vanity),
	)
	resp, err := http.Get(u)
	if err != nil {
		return "", fmt.Errorf("failed to resolve vanity URL: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("failed to resolve vanity URL (HTTP %d)", resp.StatusCode)
	}

	var parsed struct {
		Response struct {
			Success int    `json:"success"`
			SteamID string `json:"steamid"`
			Message string `json:"message"`
		} `json:"response"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return "", fmt.Errorf("failed to parse vanity URL response")
	}
	// Steam: success 1 = found
	if parsed.Response.Success != 1 || !steamID64Re.MatchString(parsed.Response.SteamID) {
		msg := parsed.Response.Message
		if msg == "" {
			msg = "vanity URL not found"
		}
		return "", fmt.Errorf("%s", msg)
	}
	return parsed.Response.SteamID, nil
}

// FetchSteamPersona looks up display name and avatar via the Steam Web API when a key is configured.
func FetchSteamPersona(steamID string) (displayName, avatarURL string) {
	cfg, err := database.GetConfig()
	if err != nil || cfg == nil || cfg.ApiKey == "" {
		return "", ""
	}

	u := fmt.Sprintf(
		"https://api.steampowered.com/ISteamUser/GetPlayerSummaries/v2/?key=%s&steamids=%s",
		url.QueryEscape(cfg.ApiKey), url.QueryEscape(steamID),
	)
	resp, err := http.Get(u)
	if err != nil {
		log.Printf("[auth] Steam persona fetch: %v", err)
		return "", ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", ""
	}

	var parsed struct {
		Response struct {
			Players []struct {
				PersonaName string `json:"personaname"`
				AvatarFull  string `json:"avatarfull"`
			} `json:"players"`
		} `json:"response"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return "", ""
	}
	if len(parsed.Response.Players) == 0 {
		return "", ""
	}
	p := parsed.Response.Players[0]
	return p.PersonaName, p.AvatarFull
}
