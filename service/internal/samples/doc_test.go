package samples

import (
	"strings"
	"testing"
)

const s64 = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

func stage(output, result string) string {
	return `{"schema": 1, "stages": [{"id": "s0", "model": {"name": "m", "rev": 1, "files": {"m.img": "` + s64 + `"}},
	 "output": "` + output + `", "result": [` + result + `]}], "trigger": {"why": "random"}}`
}

// Each output type's results are checked by that type, and nothing else.
func TestEachOutputTypeChecksItsOwnResults(t *testing.T) {
	for _, c := range []struct {
		output, result string
		ok             bool
	}{
		{"boxes", `{"box": [1, 2, 3, 4], "score": 0.5}`, true},
		{"boxes", `{"box": [1, 2, 3], "score": 0.5}`, false},
		{"boxes", `{"box": [1, 2, 3, 4], "score": 1.5}`, false},
		{"quads", `{"quad": [[0,0],[1,0],[1,1],[0,1]], "score": 0.9}`, true},
		{"quads", `{"quad": [0,0,1,0,1,1,0,1]}`, true},
		{"quads", `{"quad": [[0,0],[1,0]]}`, false},
		{"text", `{"text": "E315KH197", "conf": 0.07, "glyph_conf": [0.9, 0.4]}`, true},
		{"text", `{"text": "X", "glyph_conf": [2]}`, false},
		{"text", `{"conf": 0.5}`, false},
		{"classes", `{"label": "dog", "score": 0.6}`, true},
		{"classes", `{"score": 0.6}`, false},
		{"mask", `{"mask": "rle:3,4"}`, true},
		{"mask", `{}`, false},
	} {
		_, err := Parse([]byte(stage(c.output, c.result)), map[string]bool{})
		if (err == nil) != c.ok {
			t.Errorf("%s %s: %v", c.output, c.result, err)
		}
	}
}

func TestAModelIsItsNameAndItsFilesBytes(t *testing.T) {
	a := Model{Name: "yolov8n", Rev: 1, Files: map[string]string{"y.img": s64}}
	b := Model{Name: "yolov8n", Rev: 2, Files: map[string]string{"y.img": s64}}
	c := Model{Name: "yolov8n", Rev: 1, Files: map[string]string{"y.img": strings.Repeat("c", 64)}}
	if a.Key() != b.Key() || a.Key() == c.Key() || !strings.HasPrefix(a.Key(), "yolov8n@") {
		t.Fatalf("keys: %s %s %s", a.Key(), b.Key(), c.Key())
	}
}

func TestStagesFilesAndTriggerMustAgree(t *testing.T) {
	two := `{"schema": 1, "frame": {"file": "frame.jpg"}, "stages": [
	  {"id": "a", "model": {"name": "m", "rev": 1, "files": {"m.img": "` + s64 + `"}}, "output": "boxes", "result": [{"box": [0,0,1,1]}]},
	  {"id": "b", "parent": {"stage": "a", "item": PARENT}, "model": {"name": "n", "rev": 1, "files": {"n.img": "` + s64 + `"}},
	   "output": "text", "input": {"file": "regions/1.jpg"}, "result": [{"text": "A1"}]}],
	 "trigger": {"stage": "TRIG", "why": "disagree"}}`
	all := map[string]bool{"frame.jpg": true, "regions/1.jpg": true}
	ok := strings.NewReplacer("PARENT", "0", "TRIG", "b").Replace(two)
	if _, err := Parse([]byte(ok), all); err != nil {
		t.Fatal(err)
	}
	for name, doc := range map[string]string{
		"a parent item it does not have": strings.NewReplacer("PARENT", "3", "TRIG", "b").Replace(two),
		"a trigger on no stage":          strings.NewReplacer("PARENT", "0", "TRIG", "z").Replace(two),
	} {
		if _, err := Parse([]byte(doc), all); err == nil {
			t.Errorf("%s is taken", name)
		}
	}
	if _, err := Parse([]byte(ok), map[string]bool{"frame.jpg": true}); err == nil {
		t.Error("a named region not sent is taken")
	}
	if _, err := Parse([]byte(ok), map[string]bool{"frame.jpg": true, "regions/1.jpg": true, "regions/2.jpg": true}); err == nil {
		t.Error("a region sent but not named is taken")
	}
}
