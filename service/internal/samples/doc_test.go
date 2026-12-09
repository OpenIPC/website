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

// A stage majestic wrote in error -- the aimed vehicle filed under the
// detector (BrokenAim) -- is cut as the sample arrives, with the parent link
// to it; the stages after it are kept as they came.
func TestTheBrokenAimStageIsCutFromASample(t *testing.T) {
	doc := `{"schema": 1, "frame": {"file": "frame.jpg"}, "stages": [
	  {"id": "s0", "model": {"name": "yolov8n", "rev": 1, "files": {"y.img": "` + s64 + `"}}, "output": "boxes",
	   "result": [{"box": [1.5, 2, 30, 40], "score": 1, "track": 7, "kept": true}],
	   "logic": {"name": "lpr-aim", "rev": 12, "decision": "vehicle"}},
	  {"id": "s1", "parent": {"stage": "s0", "item": 0}, "model": {"name": "lpr_spotter", "rev": 2, "files": {"s.img": "` + s64 + `"}},
	   "output": "quads", "input": {"file": "regions/1.jpg"}, "result": [{"quad": [1,2,3,4,5,6,7,8], "score": 0.613}],
	   "logic": {"name": "lpr-pick", "rev": 12, "decision": "picked"}},
	  {"id": "s2", "parent": {"stage": "s1", "item": 0}, "model": {"name": "lpr_recognizer", "rev": 2, "files": {"r.img": "` + s64 + `"}},
	   "output": "text", "input": {"file": "regions/2.jpg"}, "result": [{"text": "A1", "conf": 0.05}],
	   "logic": {"name": "lpr-vote", "rev": 12, "decision": "not_a_vote:whole_unsure"}}],
	 "trigger": {"stage": "s2", "why": "logic_reject"}}`
	files := map[string]bool{"frame.jpg": true, "regions/1.jpg": true, "regions/2.jpg": true}
	d, err := Parse([]byte(doc), files)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Stages) != 2 || d.Stages[0].ID != "s1" || d.Stages[0].Parent != nil ||
		d.Stages[1].Parent == nil || d.Stages[1].Parent.Stage != "s1" || d.Trigger.Stage != "s2" {
		t.Fatalf("stages: %+v trigger %+v", d.Stages, d.Trigger)
	}
	raw := string(d.Raw)
	if strings.Contains(raw, "lpr-aim") || strings.Contains(raw, `"stage":"s0"`) {
		t.Fatalf("kept: %s", raw)
	}
	if !strings.Contains(raw, `0.613`) || !strings.Contains(raw, `"regions/2.jpg"`) {
		t.Fatalf("the rest changed: %s", raw)
	}
	// A sample without it is kept byte for byte.
	clean := strings.Replace(doc, `"lpr-aim"`, `"detect"`, 1)
	if d, err := Parse([]byte(clean), files); err != nil || string(d.Raw) != clean {
		t.Fatalf("a good sample is rewritten: %v", err)
	}
}

// The cut reads the document as Parse does -- escapes and the case of keys
// -- checks the sample as sent before cutting, drops a picture only the cut
// stage named, and keeps the rest of the strings as they came.
func TestTheCutReadsTheSampleAsParseDoes(t *testing.T) {
	m := func(name string) string {
		return `{"name": "` + name + `", "rev": 1, "files": {"x.img": "` + s64 + `"}}`
	}
	aim := func(logicKey, name, input string) string {
		return `{"id": "s0", "model": ` + m("yolov8n") + `, "output": "boxes", "result": [{"box": [0,0,1,1], "score": 1}],
		  ` + input + `"` + logicKey + `": {"name": "` + name + `", "rev": 12, "decision": "vehicle"}}`
	}
	spot := func(parent string) string {
		return `{"id": "s1", "parent": ` + parent + `, "model": ` + m("lpr_spotter") + `, "output": "quads",
		  "input": {"file": "regions/2.jpg"}, "result": [{"quad": [1,2,3,4,5,6,7,8], "score": 0.5}],
		  "logic": {"name": "lpr-pick", "rev": 12, "decision": "a <b> & c"}}`
	}
	doc := func(stagesKey, s0, parent string) string {
		return `{"schema": 1, "frame": {"file": "frame.jpg"}, "` + stagesKey + `": [` + s0 + `, ` + spot(parent) + `],
		  "trigger": {"stage": "s1", "why": "logic_reject"}}`
	}
	both := map[string]bool{"frame.jpg": true, "regions/2.jpg": true}
	ok := `{"stage": "s0", "item": 0}`
	for _, c := range []struct{ name, doc string }{
		{"escaped", doc("stages", aim("logic", `lpr-aim`, ""), ok)},
		{"keys in another case", doc("Stages", aim("Logic", "lpr-aim", ""), ok)},
	} {
		d, err := Parse([]byte(c.doc), both)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if len(d.Stages) != 1 || d.Stages[0].ID != "s1" || d.Stages[0].Parent != nil {
			t.Fatalf("%s: %+v", c.name, d.Stages)
		}
		if !strings.Contains(string(d.Raw), `"a <b> & c"`) {
			t.Fatalf("%s: a string was re-escaped: %s", c.name, d.Raw)
		}
	}
	// Two spellings of one key could be read as two fields: refused.
	twice := strings.Replace(doc("stages", aim("logic", "lpr-aim", ""), ok), `"trigger"`, `"Stages": [], "trigger"`, 1)
	if _, err := Parse([]byte(twice), both); err == nil {
		t.Fatal("stages twice is taken")
	}
	// A link that is wrong as sent is refused, though it names the cut stage.
	for _, bad := range []string{`{"stage": "s0", "item": 3}`, `{"stage": "s9", "item": 0}`} {
		if _, err := Parse([]byte(doc("stages", aim("logic", "lpr-aim", ""), bad)), both); err == nil {
			t.Fatalf("parent %s is taken", bad)
		}
	}
	// A picture only the cut stage named is dropped, not refused; one the
	// rest still name is kept.
	own := doc("stages", aim("logic", "lpr-aim", `"input": {"file": "regions/1.jpg"}, `), ok)
	d, err := Parse([]byte(own), map[string]bool{"frame.jpg": true, "regions/1.jpg": true, "regions/2.jpg": true})
	if err != nil || !d.Dropped["regions/1.jpg"] || len(d.Dropped) != 1 {
		t.Fatalf("its own picture: %v %v", d, err)
	}
	shared := doc("stages", aim("logic", "lpr-aim", `"input": {"file": "regions/2.jpg"}, `), ok)
	if d, err := Parse([]byte(shared), both); err != nil || len(d.Dropped) != 0 {
		t.Fatalf("a shared picture: %v %v", d, err)
	}
	// What the export reads back is cut the same way.
	if c := string(Clean([]byte(doc("Stages", aim("Logic", `lpr-aim`, ""), ok)))); strings.Contains(c, "yolov8n") ||
		strings.Contains(c, `"parent"`) {
		t.Fatalf("clean: %s", c)
	}
	if c := doc("stages", aim("logic", "detect", ""), ok); string(Clean([]byte(c))) != c {
		t.Fatal("clean rewrote a good sample")
	}
}
