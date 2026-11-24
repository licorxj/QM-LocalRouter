package scheduler

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

func TestCronGolden(t *testing.T) {
	raw, err := os.ReadFile("testdata.json")
	if err != nil { t.Fatal(err) }
	var cases []struct {
		Expr string `json:"expr"`
		Valid bool `json:"valid"`
		Minute, Hour, Dom, Mon, Dow []int
	}
	if err := json.Unmarshal(raw, &cases); err != nil { t.Fatal(err) }
	for _, tc := range cases {
		f := ParseCron(tc.Expr)
		if tc.Valid != (f != nil) {
			t.Errorf("%s: valid=%v want %v", tc.Expr, f != nil, tc.Valid)
			continue
		}
		if !tc.Valid { continue }
		for _, pair := range [][2]any{
			{"minute", SortedValues(f.Minute)}, {"hour", SortedValues(f.Hour)},
			{"dom", SortedValues(f.Dom)}, {"mon", SortedValues(f.Mon)}, {"dow", SortedValues(f.Dow)},
		} {
			name, got := pair[0].(string), pair[1]
			var want []int
			switch name {
			case "minute": want = tc.Minute
			case "hour": want = tc.Hour
			case "dom": want = tc.Dom
			case "mon": want = tc.Mon
			case "dow": want = tc.Dow
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s/%s: %v want %v", tc.Expr, name, got, want)
			}
		}
	}
}
