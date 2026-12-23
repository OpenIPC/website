package samples

import (
	"strings"
	"testing"
	"time"
)

func kinds(fl []Flag) map[string]Flag {
	out := map[string]Flag{}
	for _, f := range fl {
		out[f.Kind+"/"+f.Subject] = f
	}
	return out
}

// The scarce light is named for what it is: a model that sees almost no
// day is not one that sees almost no night, and the share is of the scarce
// side.
func TestALightSkewNamesTheScarceSide(t *testing.T) {
	o := &Overview{Storage: OverviewStorage{Readable: true, FreeBytes: 100 << 30, FloorBytes: 10 << 30},
		Models: []OverviewModel{
			{Name: "nightly", Output: "boxes", Day: 5, Night: 95, Stages: 100},
			{Name: "daily", Output: "boxes", Day: 95, Night: 5, Stages: 100},
			{Name: "even", Output: "boxes", Day: 50, Night: 50, Stages: 100},
			{Name: "few", Output: "boxes", Day: 1, Night: 0, Stages: 1},
		}}
	k := kinds(flagsOf(o, time.Now()))
	if f, ok := k["model_few_day/nightly"]; !ok || f.Value != 0.05 {
		t.Errorf("a mostly-night model: %+v", k)
	}
	if f, ok := k["model_few_night/daily"]; !ok || f.Value != 0.05 {
		t.Errorf("a mostly-day model: %+v", k)
	}
	for key := range k {
		if strings.HasSuffix(key, "/even") || strings.HasSuffix(key, "/few") {
			t.Errorf("flagged %s", key)
		}
	}
}

// A disk that could not be read is unknown, not full: no headroom is
// judged from a free space of zero.
func TestAnUnreadableDiskIsNotAFullOne(t *testing.T) {
	k := kinds(flagsOf(&Overview{Storage: OverviewStorage{FloorBytes: 10 << 30}}, time.Now()))
	if _, ok := k["disk_unreadable/"]; !ok {
		t.Errorf("no disk_unreadable: %+v", k)
	}
	if _, ok := k["headroom/"]; ok {
		t.Errorf("a headroom judged from an unread disk: %+v", k)
	}
	k = kinds(flagsOf(&Overview{Storage: OverviewStorage{Readable: true, FreeBytes: 11 << 30, FloorBytes: 10 << 30}}, time.Now()))
	if f, ok := k["headroom/"]; !ok || f.Level != "critical" {
		t.Errorf("1 GB over the floor: %+v", k)
	}
}

// A width is read only from a JSON number: a document is kept as it came,
// and a value of another type must be skipped, not fail the overview.
func TestAWidthIsOnlyEverANumber(t *testing.T) {
	q := num(`r->'box'->2`)
	if !strings.Contains(q, `jsonb_typeof(r->'box'->2) = 'number'`) {
		t.Errorf("cast without a type check: %s", q)
	}
}
