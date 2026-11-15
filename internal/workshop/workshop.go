package workshop

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// DetailsURL is the Steam Web API route that describes Workshop items. Tests
// point it at a local server.
var DetailsURL = "https://api.steampowered.com/IPublishedFileService/GetDetails/v1/"

// detailsPerRequest is how many items one request asks about. The ids travel
// in the address, which servers cut off at a few kilobytes.
const detailsPerRequest = 100

// maxDetailsBody bounds an answer: a hundred items come to well under this.
const maxDetailsBody = 8 << 20

// Details is what Steam says about one Workshop item.
type Details struct {
	// Result is 1 when the item exists and can be seen; 9 means not found.
	Result          int    `json:"result"`
	PublishedFileID string `json:"publishedfileid"`
	Title           string `json:"title"`
	TimeUpdated     int64  `json:"time_updated"`
	// ConsumerAppID is the game the item is for (0 when Steam does not say).
	ConsumerAppID int `json:"consumer_appid"`
}

// SteamAPIResponse represents the response from Steam Web API
type SteamAPIResponse struct {
	Response struct {
		PublishedFileDetails []Details `json:"publishedfiledetails"`
	} `json:"response"`
}

// withoutURL drops the address from a failed request's error. The HTTP client
// spells out the address it called, and here that address carries the API key,
// while the error ends up in the log and in answers to the browser.
func withoutURL(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) && urlErr.Err != nil {
		return urlErr.Err
	}
	return err
}

// CheckUpdate checks if a mod has been updated on Steam Workshop using the API
func CheckUpdate(workshopID, apiKey string) (time.Time, error) {
	details, err := GetModDetails([]string{workshopID}, apiKey)
	if err != nil {
		return time.Time{}, err
	}

	if len(details) == 0 {
		return time.Time{}, fmt.Errorf("no details returned for workshop ID %s", workshopID)
	}

	if details[0].Result != 1 {
		return time.Time{}, fmt.Errorf("failed to get mod details, result code: %d", details[0].Result)
	}

	return time.Unix(details[0].TimeUpdated, 0), nil
}

// GetModName fetches the mod name from the Steam API
func GetModName(workshopID, apiKey string) (string, error) {
	details, err := GetModDetails([]string{workshopID}, apiKey)
	if err != nil {
		return "", err
	}

	if len(details) == 0 {
		return "", fmt.Errorf("no details returned for workshop ID %s", workshopID)
	}

	if details[0].Result != 1 {
		return "", fmt.Errorf("failed to get mod details, result code: %d", details[0].Result)
	}

	return details[0].Title, nil
}

// GetModDetails fetches details for any number of Workshop items, asking Steam
// about a hundred at a time. It fails as a whole when one of the requests does.
func GetModDetails(workshopIDs []string, apiKey string) ([]Details, error) {
	if apiKey == "" {
		return nil, fmt.Errorf("Steam API key is not configured")
	}

	client := &http.Client{Timeout: 30 * time.Second}
	all := make([]Details, 0, len(workshopIDs))
	for start := 0; start < len(workshopIDs); start += detailsPerRequest {
		end := min(start+detailsPerRequest, len(workshopIDs))
		part, err := getDetails(client, workshopIDs[start:end], apiKey)
		if err != nil {
			return nil, err
		}
		all = append(all, part...)
	}
	return all, nil
}

func getDetails(client *http.Client, workshopIDs []string, apiKey string) ([]Details, error) {
	params := url.Values{}
	params.Add("key", apiKey)
	for i, id := range workshopIDs {
		params.Add(fmt.Sprintf("publishedfileids[%d]", i), id)
	}

	resp, err := client.Get(DetailsURL + "?" + params.Encode())
	if err != nil {
		return nil, fmt.Errorf("failed to call Steam API: %w", withoutURL(err))
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Steam API returned status code %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxDetailsBody))
	if err != nil {
		return nil, fmt.Errorf("failed to read API response: %w", err)
	}

	var apiResponse SteamAPIResponse
	if err := json.Unmarshal(body, &apiResponse); err != nil {
		return nil, fmt.Errorf("failed to parse API response: %w", err)
	}

	return apiResponse.Response.PublishedFileDetails, nil
}
