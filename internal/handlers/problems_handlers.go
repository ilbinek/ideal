package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"arma3modmanager/internal/auth"
	"arma3modmanager/internal/database"
	"arma3modmanager/internal/problems"
)

// maxSmallBody bounds the JSON body of the small settings and action endpoints.
const maxSmallBody = 64 << 10

// decodeSmallJSON reads a small JSON body into v, refusing oversized ones.
func decodeSmallJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxSmallBody)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "request too large")
			return false
		}
		writeError(w, http.StatusBadRequest, "invalid request")
		return false
	}
	return true
}

// canSeeProblem says whether a user may see a problem: it follows who may see
// the thing the problem is about.
func canSeeProblem(p *auth.Principal, pr *database.Problem) bool {
	if p == nil {
		return false
	}
	if p.IsFullAdmin {
		return true
	}
	switch pr.SubjectType {
	case problems.SubjectServer:
		return p.HasServerAccess(pr.SubjectID)
	case problems.SubjectMod, problems.SubjectDownloads:
		return p.CanManageMods
	case problems.SubjectBranch:
		return p.CanManageBranches
	default:
		// The Steam login, the host and anything unforeseen are the full admin's.
		return false
	}
}

// problemsView is what the inbox shows one user.
type problemsView struct {
	Problems []database.Problem `json:"problems"`
	// Open counts unresolved problems; Unseen those nobody has acknowledged yet.
	Open   int `json:"open"`
	Unseen int `json:"unseen"`
}

func problemsFor(p *auth.Principal, includeResolved bool) (problemsView, error) {
	all, err := database.ListProblems(includeResolved, 0)
	if err != nil {
		return problemsView{}, err
	}
	view := problemsView{Problems: make([]database.Problem, 0, len(all))}
	for i := range all {
		if !canSeeProblem(p, &all[i]) {
			continue
		}
		view.Problems = append(view.Problems, all[i])
		if all[i].ResolvedAt == 0 {
			view.Open++
			if all[i].AckedAt == 0 {
				view.Unseen++
			}
		}
	}
	return view, nil
}

// ListProblemsHandler returns the problems inbox. ?state=all adds the history of
// resolved problems.
func ListProblemsHandler(w http.ResponseWriter, r *http.Request) {
	view, err := problemsFor(auth.FromContext(r.Context()), r.URL.Query().Get("state") == "all")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load problems")
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// visibleProblem loads the problem named in the path if the caller may see it.
// A problem the caller may not see is reported as missing, not as forbidden.
func visibleProblem(w http.ResponseWriter, r *http.Request) (*database.Problem, *auth.Principal, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid problem id")
		return nil, nil, false
	}
	p := auth.FromContext(r.Context())
	pr, err := database.GetProblem(id)
	if errors.Is(err, database.ErrProblemNotFound) || (err == nil && !canSeeProblem(p, pr)) {
		writeError(w, http.StatusNotFound, "problem not found")
		return nil, nil, false
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load problem")
		return nil, nil, false
	}
	return pr, p, true
}

// AckProblemHandler marks a problem as seen.
func AckProblemHandler(w http.ResponseWriter, r *http.Request) {
	pr, p, ok := visibleProblem(w, r)
	if !ok {
		return
	}
	if err := problems.Ack(pr.ID, p.DisplayName); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to acknowledge problem")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// AckAllProblemsHandler marks every problem the caller can see as seen.
func AckAllProblemsHandler(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	view, err := problemsFor(p, false)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load problems")
		return
	}
	for i := range view.Problems {
		if view.Problems[i].AckedAt != 0 {
			continue
		}
		if err := problems.Ack(view.Problems[i].ID, p.DisplayName); err != nil {
			writeError(w, http.StatusInternalServerError, "failed to acknowledge problems")
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// DismissProblemHandler closes a problem by hand. A lasting condition cannot be
// dismissed: it would only be raised again at the next check, so it is
// acknowledged instead and closes by itself when it ends.
func DismissProblemHandler(w http.ResponseWriter, r *http.Request) {
	pr, p, ok := visibleProblem(w, r)
	if !ok {
		return
	}
	if problems.IsCondition(pr.Kind) {
		writeError(w, http.StatusConflict, "this problem closes by itself once it is fixed; acknowledge it instead")
		return
	}
	if err := problems.Dismiss(pr.ID, p.DisplayName); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to dismiss problem")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// GetMonitorSettingsHandler returns the thresholds of Ideal's own health checks.
func GetMonitorSettingsHandler(w http.ResponseWriter, r *http.Request) {
	view, err := loadMonitorView()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load settings")
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// monitorView is every threshold of Ideal's own checks in one place. They are
// stored where each belongs; the page shows them together.
type monitorView struct {
	database.MonitorSettings
	// FrozenAfterSec is how long a server in a mission may go without a sign
	// of its game loop before it is marked as frozen.
	FrozenAfterSec int `json:"frozenAfterSec"`
	// PlayerLogDays is how long the servers' player logs are kept.
	PlayerLogDays int `json:"playerLogDays"`
}

func loadMonitorView() (*monitorView, error) {
	settings, err := database.GetMonitorSettings()
	if err != nil {
		return nil, err
	}
	agentSettings, err := database.GetAgentSettings()
	if err != nil {
		return nil, err
	}
	return &monitorView{MonitorSettings: *settings, FrozenAfterSec: agentSettings.FrozenAfterSec, PlayerLogDays: agentSettings.PlayerLogDays}, nil
}

// PutMonitorSettingsHandler saves the health-check thresholds and applies them
// right away.
func PutMonitorSettingsHandler(w http.ResponseWriter, r *http.Request) {
	// A field that is left out keeps its value: a page from before a setting
	// existed must not reset it to zero by saving the ones it knows.
	var body struct {
		LowDiskWarnGB  *int `json:"lowDiskWarnGb"`
		DiskReserveGB  *int `json:"diskReserveGb"`
		FrozenAfterSec *int `json:"frozenAfterSec"`
		PlayerLogDays  *int `json:"playerLogDays"`
		MetricsDays    *int `json:"metricsRetentionDays"`
	}
	if !decodeSmallJSON(w, r, &body) {
		return
	}
	current, err := database.GetMonitorSettings()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load settings")
		return
	}
	next := *current
	if body.LowDiskWarnGB != nil {
		next.LowDiskWarnGB = *body.LowDiskWarnGB
	}
	if body.DiskReserveGB != nil {
		next.DiskReserveGB = *body.DiskReserveGB
	}
	if body.MetricsDays != nil {
		next.MetricsRetentionDays = *body.MetricsDays
	}
	if next.MetricsRetentionDays < database.MinMetricsRetentionDays || next.MetricsRetentionDays > database.MaxMetricsRetentionDays {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("the servers' history can be kept for %d to %d days",
			database.MinMetricsRetentionDays, database.MaxMetricsRetentionDays))
		return
	}
	if next.LowDiskWarnGB < 0 || next.LowDiskWarnGB > database.MaxLowDiskWarnGB {
		writeError(w, http.StatusBadRequest, "the low disk warning must be between 0 and "+strconv.Itoa(database.MaxLowDiskWarnGB)+" GB")
		return
	}
	if next.DiskReserveGB < 0 || next.DiskReserveGB > database.MaxDiskReserveGB {
		writeError(w, http.StatusBadRequest, "the space to keep free must be between 0 and "+strconv.Itoa(database.MaxDiskReserveGB)+" GB")
		return
	}
	if body.FrozenAfterSec != nil {
		if *body.FrozenAfterSec < database.MinFrozenAfterSec || *body.FrozenAfterSec > database.MaxFrozenAfterSec {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("the time before a server counts as frozen must be between %d and %d seconds",
				database.MinFrozenAfterSec, database.MaxFrozenAfterSec))
			return
		}
	}
	if body.PlayerLogDays != nil {
		if *body.PlayerLogDays < database.MinPlayerLogDays || *body.PlayerLogDays > database.MaxPlayerLogDays {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("the player log can be kept for %d to %d days",
				database.MinPlayerLogDays, database.MaxPlayerLogDays))
			return
		}
	}
	if err := database.SaveMonitorSettings(next); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to save settings")
		return
	}
	if body.PlayerLogDays != nil {
		if err := database.SetAgentPlayerLogDays(*body.PlayerLogDays); err != nil {
			writeError(w, http.StatusInternalServerError, "failed to save settings")
			return
		}
	}
	if body.FrozenAfterSec != nil {
		if err := database.SetAgentFrozenAfter(*body.FrozenAfterSec); err != nil {
			writeError(w, http.StatusInternalServerError, "failed to save settings")
			return
		}
	}
	go problems.RecheckDisk()
	view, err := loadMonitorView()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load settings")
		return
	}
	writeJSON(w, http.StatusOK, view)
}
