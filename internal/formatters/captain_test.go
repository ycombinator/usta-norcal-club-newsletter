package formatters

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/ycombinator/usta-norcal-club-newsletter/internal/usta"
)

func makeCaptainTestData() *PreparedData {
	org := &usta.Organization{ID: 225, Name: "Almaden Swim Racquet Club"}
	opponent := &usta.Organization{ID: 300, Name: "Almaden Valley Athletic Club"}
	homeTeam := &usta.Team{
		ID:           1,
		Name:         "2026 Adult 18+ Womens 3.5",
		Code:         "ASRC 18AW3.5A",
		Captain:      "Rick McKinney",
		Organization: org,
	}
	visitingTeam := &usta.Team{
		ID:           2,
		Name:         "2026 Adult 18+ Womens 3.5",
		Captain:      "Opponent Captain",
		Organization: opponent,
	}
	org.Teams = []*usta.Team{homeTeam}

	pastDate := time.Date(2026, 7, 10, 18, 30, 0, 0, time.Local)
	futureDate := time.Date(2026, 7, 14, 18, 30, 0, 0, time.Local)

	past := AnnotatedMatch{
		Match: usta.Match{
			Date:         pastDate,
			HasTime:      true,
			HomeTeam:     homeTeam,
			VisitingTeam: visitingTeam,
		},
	}
	past.Match.Outcome.WinningTeam = homeTeam
	past.Match.Outcome.WinnerPoints = 3
	past.Match.Outcome.LoserPoints = 2

	future := usta.Match{
		Date:         futureDate,
		HasTime:      true,
		HomeTeam:     visitingTeam,
		VisitingTeam: homeTeam,
	}

	return &PreparedData{
		Org:           org,
		PastMatches:   []AnnotatedMatch{past},
		FutureMatches: []usta.Match{future},
		OrgNames:      makeTestOrgNames(),
	}
}

func TestCaptainIncludedInReports(t *testing.T) {
	data := makeCaptainTestData()

	t.Run("console live data", func(t *testing.T) {
		var buf bytes.Buffer
		cfg := Config{Reader: strings.NewReader(""), Writer: &buf}
		f := NewConsoleFormatter()

		require.NoError(t, f.FormatRecent(data, cfg))
		require.NoError(t, f.FormatUpcoming(data, cfg))

		out := buf.String()
		require.Contains(t, out, "(Rick McKinney)")
		require.NotContains(t, out, "Opponent Captain")
	})

	t.Run("datafile round-trip and console", func(t *testing.T) {
		var buf bytes.Buffer
		df := NewDataFile(data, strings.NewReader(""), &buf)
		require.Len(t, df.PastMatches, 1)
		require.Equal(t, "Rick McKinney", df.PastMatches[0].Captain)
		require.Len(t, df.FutureMatches, 1)
		require.Equal(t, "Rick McKinney", df.FutureMatches[0].Captain)

		fromDF := &PreparedData{DataFile: df}
		var outBuf bytes.Buffer
		cfg := Config{Reader: strings.NewReader(""), Writer: &outBuf}
		f := NewConsoleFormatter()

		require.NoError(t, f.FormatRecent(fromDF, cfg))
		require.NoError(t, f.FormatUpcoming(fromDF, cfg))
		require.Contains(t, outBuf.String(), "(Rick McKinney)")
	})

	t.Run("html recent and upcoming", func(t *testing.T) {
		var buf bytes.Buffer
		recent := BuildRecentResultsData(data.Org, data.PastMatches, data.OrgNames, strings.NewReader(""), &buf)
		recentHTML, err := RenderRecentResultsHTML(recent)
		require.NoError(t, err)
		require.Contains(t, recentHTML, "(Rick McKinney)")
		require.NotContains(t, recentHTML, "Opponent Captain")

		upcoming := BuildUpcomingMatchesData(data.Org, data.FutureMatches, data.OrgNames, nil, strings.NewReader(""), &buf)
		upcomingHTML, err := RenderUpcomingMatchesHTML(upcoming)
		require.NoError(t, err)
		require.Contains(t, upcomingHTML, "Rick McKinney")
		require.NotContains(t, upcomingHTML, "Opponent Captain")
	})
}
