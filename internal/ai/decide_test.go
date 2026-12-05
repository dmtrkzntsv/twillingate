package ai

import (
	"context"
	"io"
	"net/http"
	"testing"
)

func TestDecideSendsTheRequest(t *testing.T) {
	u := newUpstream(t, func(_ int, w http.ResponseWriter, _ map[string]any) {
		_, _ = io.WriteString(w, `{"answers":{"s":{"type":"noul","noul":0.93,"confidence":0.8}}}`)
	})
	qs := map[string]Question{"s": {Type: QuestionNoul, Instructions: "is it spam?", Criteria: map[string]string{"true": "spam", "false": "genuine"}}}
	got, err := New(u.cfg(), StaticToken("k"), nil).Decide(context.Background(), map[string]any{"form": "contact"}, qs)
	if err != nil {
		t.Fatal(err)
	}
	a, ok := got["s"]
	if !ok || a.Type != QuestionNoul || a.Noul == nil || *a.Noul != 0.93 || a.Confidence == nil || *a.Confidence != 0.8 {
		t.Fatalf("answers = %+v", got)
	}
	b := u.body(0)
	if b["model"] != "d1" {
		t.Errorf("model = %v", b["model"])
	}
	if st, _ := b["state"].(map[string]any); st["form"] != "contact" {
		t.Errorf("state = %v", b["state"])
	}
	q, _ := b["questions"].(map[string]any)["s"].(map[string]any)
	if q["type"] != "noul" || q["instructions"] != "is it spam?" || q["criteria"].(map[string]any)["true"] != "spam" {
		t.Errorf("questions = %v", b["questions"])
	}
	if u.auth(0) != "Bearer k" {
		t.Errorf("Authorization = %q", u.auth(0))
	}
}

func TestDecideNilStateIsAnObject(t *testing.T) {
	u := newUpstream(t, func(_ int, w http.ResponseWriter, _ map[string]any) { _, _ = io.WriteString(w, `{"answers":{}}`) })
	if _, err := New(u.cfg(), StaticToken("k"), nil).Decide(context.Background(), nil, map[string]Question{"s": {Type: QuestionNoul}}); err != nil {
		t.Fatal(err)
	}
	if _, ok := u.body(0)["state"].(map[string]any); !ok {
		t.Errorf("state = %#v, want {}", u.body(0)["state"])
	}
}

func TestDecideNoQuestionsSendsNothing(t *testing.T) {
	u := newUpstream(t, func(_ int, w http.ResponseWriter, _ map[string]any) {})
	got, err := New(u.cfg(), StaticToken("k"), nil).Decide(context.Background(), nil, nil)
	if err != nil || len(got) != 0 || u.n.Load() != 0 {
		t.Errorf("got %v, %v, %d requests", got, err, u.n.Load())
	}
}

func TestDecideDropsRefusalsAndWrongTypes(t *testing.T) {
	u := newUpstream(t, func(_ int, w http.ResponseWriter, _ map[string]any) {
		_, _ = io.WriteString(w, `{"answers":{
			"ok_noul":       {"type":"noul","noul":0.2,"confidence":7},
			"ok_choice":     {"type":"choice","choice":"b","confidence":0.6},
			"conf_text":     {"type":"noul","noul":0.4,"confidence":"high"},
			"refused":       {"type":"refusal","reason":"no"},
			"wrong_type":    {"type":"choice","choice":"a"},
			"noul_missing":  {"type":"noul"},
			"noul_range":    {"type":"noul","noul":1.5},
			"noul_string":   {"type":"noul","noul":"0.9"},
			"choice_other":  {"type":"choice","choice":"z"},
			"choice_empty":  {"type":"choice","choice":""},
			"not_asked":     {"type":"noul","noul":0.5},
			"garbage":       17
		}}`)
	})
	noul := Question{Type: QuestionNoul, Instructions: "i"}
	choice := Question{Type: QuestionChoice, Instructions: "i", Criteria: map[string]string{"a": "A", "b": "B"}}
	qs := map[string]Question{
		"ok_noul": noul, "ok_choice": choice, "refused": noul, "wrong_type": noul,
		"noul_missing": noul, "noul_range": noul, "noul_string": noul,
		"choice_other": choice, "choice_empty": choice, "garbage": noul, "unanswered": noul,
		"conf_text": noul,
	}
	got, err := New(u.cfg(), StaticToken("k"), nil).Decide(context.Background(), nil, qs)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Errorf("answers = %v, want only ok_noul, ok_choice and conf_text", keys(got))
	}
	if a, ok := got["conf_text"]; !ok || a.Noul == nil || *a.Noul != 0.4 || a.Confidence != nil {
		t.Errorf("conf_text = %+v, %v: an unreadable confidence must drop only the confidence", a, ok)
	}
	if a := got["ok_noul"]; a.Noul == nil || *a.Noul != 0.2 || a.Confidence != nil {
		t.Errorf("ok_noul = %+v", a)
	}
	if a := got["ok_choice"]; a.Choice != "b" || a.Confidence == nil || *a.Confidence != 0.6 {
		t.Errorf("ok_choice = %+v", a)
	}
}

func TestDecideMalformedReply(t *testing.T) {
	for name, body := range map[string]string{"not json": "<html>", "no answers": `{}`} {
		t.Run(name, func(t *testing.T) {
			u := newUpstream(t, func(_ int, w http.ResponseWriter, _ map[string]any) { _, _ = io.WriteString(w, body) })
			if _, err := New(u.cfg(), StaticToken("k"), nil).Decide(context.Background(), nil, map[string]Question{"s": {Type: QuestionNoul}}); err == nil {
				t.Fatal("no error")
			}
		})
	}
}

func keys(m map[string]Answer) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}
