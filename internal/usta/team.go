package usta

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
	"github.com/pkg/errors"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"
)

const (
	teamURL = "https://leagues.ustanorcal.com/teaminfo.asp?id=%d"
)

var (
	tz, _ = time.LoadLocation("America/Los_Angeles")
	// timeRegex matches the usual "All 3 at 7:30 PM ..." format used for
	// regular-season and playoff matches.
	timeRegex = regexp.MustCompile(`at[^\d]+(\d+):(\d\d)\s+([aApP]M)`)
	// bareTimeRegex matches the 24-hour "HH:MM:SS" format used for some
	// Sectional matches, which don't include an "at" prefix or AM/PM suffix.
	bareTimeRegex = regexp.MustCompile(`^(\d{1,2}):(\d{2}):\d{2}$`)
	// bareAMPMTimeRegex matches the 12-hour "H:MMam"/"H:MM am" format used by
	// other Sectional matches, which omit the "at" prefix and any space
	// before the AM/PM marker.
	bareAMPMTimeRegex = regexp.MustCompile(`^(\d{1,2}):(\d\d)\s*([aApP][mM])$`)
)

// Team represents a USTA NorCal team.
type Team struct {
	ID           int           `json:"id"`
	Organization *Organization `json:"organization"`
	Name         string        `json:"name"`
	Code         string        `json:"code,omitempty"`
	Captain      string        `json:"captain,omitempty"`
	Matches      []Match       `json:"matches"`
	Extra        bool          `json:"extra,omitempty"`

	doc *goquery.Document
}

// LoadTeam loads a team's information for the given team ID.
func LoadTeam(ctx context.Context, id int) (*Team, error) {
	cacheKey := fmt.Sprintf("team:%d", id)

	// Use singleflight to deduplicate concurrent requests
	result, err, _ := teamGroup.Do(cacheKey, func() (interface{}, error) {
		if cached, ok := teamCache.get(cacheKey); ok {
			slog.Debug("team cache hit", "team_id", id)
			return cached.(*Team), nil
		}

		u := fmt.Sprintf(teamURL, id)
		slog.Debug("fetching team page", "team_id", id, "url", u)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, errors.Wrap(err, "could not create team request")
		}
		res, err := httpClient.Do(req)
		if err != nil {
			return nil, errors.Wrap(err, "could not fetch team page")
		}
		defer res.Body.Close()
		if res.StatusCode != 200 {
			return nil, fmt.Errorf("error fetching team page, code: %d", res.StatusCode)
		}

		doc, err := goquery.NewDocumentFromReader(res.Body)
		if err != nil {
			return nil, errors.Wrap(err, "could not read team page")
		}

		t := new(Team)
		t.doc = doc
		t.ID = id

		t.Name = doc.Find("table tbody tr td b").First().Text()

		// The short code (e.g. "ALMADEN SR 40MX7.0A") is the text in the same
		// cell immediately after the team name <b> element.
		nameCell := doc.Find("table tbody tr td b").First().Parent()
		cellText := strings.TrimSpace(nameCell.Text())
		t.Code = strings.TrimSpace(strings.TrimPrefix(cellText, t.Name))
		t.Captain = parseCaptain(doc)

		teamCache.set(cacheKey, t)

		return t, nil
	})

	if err != nil {
		return nil, err
	}

	return result.(*Team), nil
}

// LoadOrganization loads the organization for a team.
func (t *Team) LoadOrganization(ctx context.Context) (*Team, error) {
	if t.Organization != nil {
		return t, nil
	}

	var orgID int

	t.doc.Find("a").Each(func(i int, sel *goquery.Selection) {
		if orgID != 0 {
			return
		}

		u, exists := sel.Attr("href")
		if !exists {
			return
		}

		if strings.HasPrefix(u, "organization.asp?") {
			pu, err := url.Parse(u)
			if err != nil {
				return
			}

			v := pu.Query().Get("id")
			oID, err := strconv.ParseInt(v, 10, 0)
			if err != nil {
				return
			}

			orgID = int(oID)
		}
	})

	o, err := LoadOrganization(ctx, orgID)
	if err != nil {
		return nil, errors.Wrapf(err, "could not load organization for team ID = %d", t.ID)
	}
	t.Organization = o

	return t, nil
}

// LoadMatches loads the matches for a team.
func (t *Team) LoadMatches(ctx context.Context) (*Team, error) {
	if t.Matches != nil {
		slog.Debug("matches already loaded", "team_id", t.ID)
		return t, nil
	}
	slog.Debug("parsing matches", "team_id", t.ID, "team_name", t.Name)

	// First pass: collect all match data and opposing team IDs
	type matchData struct {
		matchNumber   int
		matchTypeHint string
		date          time.Time
		hasTime       bool
		teamID        int
		location      string
		outcomeVerb   string
		winnerPoints  int
		loserPoints   int
	}

	var matchDataList []matchData
	var opposingTeamIDs []int

	t.doc.Find("table tbody tr td table tbody tr").Each(func(i int, sel *goquery.Selection) {
		bgcolor, exists := sel.Attr("bgcolor")
		if !exists {
			return
		}

		if bgcolor != "white" && bgcolor != "#D2D2FF" {
			return
		}

		cells := sel.Find("td")
		if cells.Length() < 2 {
			return
		}

		// Parse match number and type from column 1.
		// Regular season: "2 (4/13-4/19) Full RR#1" — first field is the round number.
		// Playoffs: "PlayOff" — no round number.
		// Sectionals: "Sectionals" — no round number.
		matchNumText := strings.TrimSpace(cells.Get(1).FirstChild.Data)
		matchNum, _ := strconv.Atoi(strings.Fields(matchNumText)[0])
		matchTypeHint := parseMatchTypeHint(matchNumText)

		// Parse match date
		c := cells.Get(2).FirstChild
		if c.NextSibling != nil {
			c = c.NextSibling.FirstChild
		}

		v := strings.TrimSpace(c.Data)
		dt, err := time.ParseInLocation("01/02/06", v, tz)
		if err != nil {
			return
		}

		// Parse match times
		c = cells.Get(4).FirstChild

		v = strings.TrimSpace(c.Data)
		hour, minute, err := parseTime(v)
		if err != nil {
			return
		}
		hasTime := hour > 0
		if hasTime {
			dt = time.Date(dt.Year(), dt.Month(), dt.Day(), hour, minute, 0, 0, dt.Location())
		}

		// Parse opposing team ID
		v = cells.Get(5).FirstChild.Attr[0].Val
		teamID, err := parseTeamID(v)
		if err != nil {
			return
		}

		// Parse location (home or away)
		location := sel.Find("td").Get(6).FirstChild.Data

		// Parse outcome
		v = sel.Find("td").Get(7).FirstChild.Data
		verb, winnerPoints, loserPoints, err := parseOutcome(v)
		if err != nil {
			return
		}

		matchDataList = append(matchDataList, matchData{
			matchNumber:   matchNum,
			matchTypeHint: matchTypeHint,
			date:          dt,
			hasTime:       hasTime,
			teamID:        teamID,
			location:      location,
			outcomeVerb:   verb,
			winnerPoints:  winnerPoints,
			loserPoints:   loserPoints,
		})
		opposingTeamIDs = append(opposingTeamIDs, teamID)
	})

	// Second pass: load all opposing teams in parallel
	type teamResult struct {
		team *Team
		err  error
		idx  int
	}

	teamChan := make(chan teamResult, len(opposingTeamIDs))

	for idx, teamID := range opposingTeamIDs {
		go func(idx, teamID int) {
			team, err := LoadTeam(ctx, teamID)
			teamChan <- teamResult{team: team, err: err, idx: idx}
		}(idx, teamID)
	}

	// Collect results
	opposingTeams := make([]*Team, len(opposingTeamIDs))
	for range opposingTeamIDs {
		result := <-teamChan
		if result.err != nil {
			continue // Skip teams that failed to load
		}
		opposingTeams[result.idx] = result.team
	}

	slog.Debug("loaded opposing teams", "team_id", t.ID, "match_count", len(matchDataList))

	for idx, md := range matchDataList {
		o := opposingTeams[idx]
		if o == nil {
			continue // Skip if team failed to load
		}

		var homeTeam, visitingTeam *Team
		if md.location == "Home" {
			homeTeam = t
			visitingTeam = o
		} else {
			homeTeam = o
			visitingTeam = t
		}

		m := Match{
			Number:        md.matchNumber,
			Date:          md.date,
			HasTime:       md.hasTime,
			HomeTeam:      homeTeam,
			VisitingTeam:  visitingTeam,
			MatchTypeHint: md.matchTypeHint,
		}

		if md.outcomeVerb != "" {
			var winningTeam *Team
			if md.outcomeVerb == "Won" {
				winningTeam = t
			} else {
				winningTeam = o
			}

			outcome := struct {
				WinningTeam  *Team
				WinnerPoints int
				LoserPoints  int
			}{
				WinningTeam:  winningTeam,
				WinnerPoints: md.winnerPoints,
				LoserPoints:  md.loserPoints,
			}

			m.Outcome = outcome
		}

		t.Matches = append(t.Matches, m)
	}

	return t, nil
}

func (t *Team) ShortName() string {
	var shortName = t.Name

	// Strip current year out of short name
	year := time.Now().Format("2006")
	shortName = strings.Replace(shortName, year+" ", "", -1)

	// Abbreviate "& Over"
	shortName = strings.Replace(shortName, " & Over", "+", -1)

	return shortName
}
func parseTime(u string) (int, int, error) {
	u = strings.TrimSpace(u)
	if u == "" {
		return 0, 0, nil
	}

	if bareParts := bareTimeRegex.FindStringSubmatch(u); bareParts != nil {
		hour, err := strconv.Atoi(bareParts[1])
		if err != nil {
			return 0, 0, err
		}

		minute, err := strconv.Atoi(bareParts[2])
		if err != nil {
			return 0, 0, err
		}

		return hour, minute, nil
	}

	parts := timeRegex.FindStringSubmatch(u)
	if parts == nil {
		parts = bareAMPMTimeRegex.FindStringSubmatch(u)
	}
	if len(parts) < 4 {
		return 0, 0, nil
	}
	hour, err := strconv.Atoi(string(parts[1]))
	if err != nil {
		return 0, 0, err
	}

	minute, err := strconv.Atoi(string(parts[2]))
	if err != nil {
		return 0, 0, err
	}

	ampm := strings.ToLower(string(parts[3]))
	if ampm == "pm" && hour < 12 {
		hour += 12
	} else if ampm == "am" && hour == 12 {
		hour = 0
	}

	return hour, minute, nil
}
func parseTeamID(u string) (int, error) {
	pu, err := url.Parse(u)
	if err != nil {
		return 0, fmt.Errorf("could not parse team URL: %w", err)
	}

	v := pu.Query().Get("id")
	teamID, err := strconv.ParseInt(v, 10, 0)
	if err != nil {
		return 0, fmt.Errorf("could not parse team ID from team URL: %w", err)
	}

	return int(teamID), nil
}

func parseMatchTypeHint(matchNumText string) string {
	lower := strings.ToLower(matchNumText)
	if strings.Contains(lower, "playoff") {
		return "playoff"
	}
	if strings.Contains(lower, "sectional") {
		return "sectionals"
	}
	return ""
}

func parseOutcome(outcome string) (string, int, int, error) {
	outcome = strings.TrimSpace(outcome)
	parts := strings.Split(outcome, " ")
	if len(parts) != 2 {
		return "", 0, 0, nil
	}

	verb := parts[0]
	points := strings.Split(parts[1], "-")

	points1, err := strconv.ParseInt(points[0], 10, 0)
	if err != nil {
		return "", 0, 0, err
	}

	points2, err := strconv.ParseInt(points[1], 10, 0)
	if err != nil {
		return "", 0, 0, err
	}

	var winnerPoints, loserPoints int64
	if points1 > points2 {
		winnerPoints = points1
		loserPoints = points2
	} else {
		winnerPoints = points2
		loserPoints = points1
	}

	return verb, int(winnerPoints), int(loserPoints), nil
}

// parseCaptain extracts the primary captain name from a USTA NorCal team page.
// Team pages render the captain in a leaf div such as:
//
//	<div>Captain: <a href="playermatches.asp?id=..."><b>Last, First</b></a>...</div>
func parseCaptain(doc *goquery.Document) string {
	var captain string
	doc.Find("div").EachWithBreak(func(_ int, sel *goquery.Selection) bool {
		if sel.Find("div").Length() > 0 {
			return true
		}
		text := strings.TrimSpace(sel.Text())
		if !strings.HasPrefix(text, "Captain:") {
			return true
		}
		name := strings.TrimSpace(sel.Find("a[href*='playermatches.asp']").First().Text())
		if name != "" {
			captain = formatCaptainName(name)
			return false
		}
		return true
	})
	return captain
}

func formatCaptainName(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if parts := strings.SplitN(raw, ",", 2); len(parts) == 2 {
		last := strings.TrimSpace(parts[0])
		first := strings.TrimSpace(parts[1])
		if first != "" && last != "" {
			raw = first + " " + last
		}
	}
	// Normalize ALL-CAPS names (e.g. "SAXON, KRISTEN") while preserving
	// mixed-case surnames such as "McKinney".
	if raw == strings.ToUpper(raw) {
		raw = cases.Title(language.English).String(strings.ToLower(raw))
	}
	return raw
}
