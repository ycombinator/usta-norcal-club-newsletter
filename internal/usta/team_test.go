package usta

import (
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"
	"github.com/stretchr/testify/require"
)

func TestParseCaptain(t *testing.T) {
	cases := map[string]struct {
		html string
		want string
	}{
		"standard bold captain": {
			html: `<html><body><div>Captain: <a href="playermatches.asp?id=183969"><b>Caouette, Cory</b></a><br />Email: <a href="Javascript:PopupWin('email.asp?id=183969')">Send E-mail</a></div></body></html>`,
			want: "Cory Caouette",
		},
		"all caps normalized": {
			html: `<html><body><div>Captain: <a href="playermatches.asp?id=249774"><b>SAXON, KRISTEN</b></a></div></body></html>`,
			want: "Kristen Saxon",
		},
		"preserves mixed case surname": {
			html: `<html><body><div>Captain: <a href="playermatches.asp?id=239490"><b>McKinney, Rick</b></a></div></body></html>`,
			want: "Rick McKinney",
		},
		"ignores co-captain and outer wrapper div": {
			html: `<html><body><div><div>Co-Captain: <a href="playermatches.asp?id=1">Opp, Theresa</a></div><div>Captain: <a href="playermatches.asp?id=2"><b>Duong, Patricia</b></a></div></div></body></html>`,
			want: "Patricia Duong",
		},
		"no captain": {
			html: `<html><body><div>Co-Captain: <a href="playermatches.asp?id=1">Opp, Theresa</a></div></body></html>`,
			want: "",
		},
		"empty captain name": {
			html: `<html><body><div>Captain: <a href="playermatches.asp?id=2"></a></div></body></html>`,
			want: "",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			doc, err := goquery.NewDocumentFromReader(strings.NewReader(tc.html))
			require.NoError(t, err)
			require.Equal(t, tc.want, parseCaptain(doc))
		})
	}
}

func TestParseTime(t *testing.T) {
	cases := map[string]struct {
		hour   int
		minute int
		error  string
	}{
		"All 3 at 7:30 PM": {19, 30, ""},
		"All 3 at 9:30 AM backup(Sundays ) if raining":          {9, 30, ""},
		"3/1 at 6:30 PM and 7:45 PM Gate Code 24865":            {18, 30, ""},
		"All 3 at 2:00 PM Courts 7, 8 and 9":                    {14, 0, ""},
		"All 3 at 11:00 AM Warm up court available at 10:30am.": {11, 0, ""},
		"All 3 at 12:00 PM CTS 3,4,5":                           {12, 0, ""},
		"All 4 at 12:30 PM":                                     {12, 30, ""},
		"All 3 at 12:00 AM":                                     {0, 0, ""},
		"All 3 at 12:30 AM":                                     {0, 30, ""},
		"08:00:00":                                              {8, 0, ""},
		"13:00:00":                                              {13, 0, ""},
		"09:30:00":                                              {9, 30, ""},
		"8:00am":                                                {8, 0, ""},
		"8:00pm":                                                {20, 0, ""},
		"12:00am":                                               {0, 0, ""},
		"12:30pm":                                               {12, 30, ""},
	}

	for input, test := range cases {
		t.Run(input, func(t *testing.T) {
			hour, min, err := parseTime(input)
			if test.error != "" {
				require.Equal(t, test.error, err.Error())
			} else {
				require.NoError(t, err)
				require.Equal(t, test.hour, hour)
				require.Equal(t, test.minute, min)
			}
		})
	}
}
