package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
)

// Question types.
const (
	QuestionNoul   = "noul"
	QuestionChoice = "choice"
)

// MaxDecisionQuestions is the most questions one decisions request may carry
// (the provider refuses more).
const MaxDecisionQuestions = 200

// MaxDecisionChoices is the most options one choice question may carry.
const MaxDecisionChoices = 255

// Question is one decision about the request's state. For a noul question
// Criteria holds the "true" and "false" descriptions; for a choice it maps
// each option key to its description.
type Question struct {
	Type         string            `json:"type"`
	Instructions string            `json:"instructions"`
	Criteria     map[string]string `json:"criteria,omitempty"`
}

// Answer is the provider's answer to one question: Noul (0..1) for a noul
// question, Choice (one of the criteria keys) for a choice. Confidence is
// set when the provider sent one.
type Answer struct {
	Type       string   `json:"type"`
	Noul       *float64 `json:"noul"`
	Choice     string   `json:"choice"`
	Confidence *float64 `json:"confidence"`
}

type decisionPayload struct {
	Model     string              `json:"model"`
	State     any                 `json:"state"`
	Questions map[string]Question `json:"questions"`
}

type decisionReply struct {
	Answers map[string]json.RawMessage `json:"answers"`
}

// wireAnswer is an answer as sent. Confidence is read on its own: an
// unreadable one is dropped, not the answer.
type wireAnswer struct {
	Type       string          `json:"type"`
	Noul       *float64        `json:"noul"`
	Choice     string          `json:"choice"`
	Confidence json.RawMessage `json:"confidence"`
}

// Decide sends one decisions request about state (marshalled as JSON) and
// returns the answers by question id. A refusal, a missing answer, an
// answer of the wrong type or out of range, or one to a question not asked
// is left out: not answered, never a verdict.
func (c *Client) Decide(ctx context.Context, state any, questions map[string]Question) (map[string]Answer, error) {
	if !c.HasDecisions() {
		return nil, ErrDecisionsOff
	}
	if len(questions) == 0 {
		return map[string]Answer{}, nil
	}
	if len(questions) > MaxDecisionQuestions {
		return nil, fmt.Errorf("ai: a decisions request carries at most %d questions", MaxDecisionQuestions)
	}
	for _, q := range questions {
		if len(q.Criteria) > MaxDecisionChoices {
			return nil, fmt.Errorf("ai: a choice question carries at most %d options", MaxDecisionChoices)
		}
	}
	if state == nil {
		state = struct{}{} // the provider refuses a null state
	}
	raw, status, err := c.post(ctx, c.cfg.DecisionsURL, decisionPayload{Model: c.cfg.DecisionModel, State: state, Questions: questions})
	if err != nil {
		return nil, err
	}
	if status/100 != 2 {
		he, _ := parseError(status, raw)
		return nil, he
	}
	var out decisionReply
	if err := json.Unmarshal(raw, &out); err != nil || out.Answers == nil {
		return nil, ErrMalformedResponse
	}
	answers := make(map[string]Answer, len(out.Answers))
	for id, rawAnswer := range out.Answers {
		q, asked := questions[id]
		var w wireAnswer
		if !asked || json.Unmarshal(rawAnswer, &w) != nil {
			continue
		}
		a := Answer{Type: w.Type, Noul: w.Noul, Choice: w.Choice}
		if !valid(q, a) {
			continue
		}
		var conf float64
		if json.Unmarshal(w.Confidence, &conf) == nil && unit(conf) {
			a.Confidence = &conf
		}
		answers[id] = a
	}
	return answers, nil
}

func valid(q Question, a Answer) bool {
	if a.Type != q.Type {
		return false // a refusal lands here too
	}
	switch q.Type {
	case QuestionNoul:
		return a.Noul != nil && unit(*a.Noul)
	case QuestionChoice:
		if a.Choice == "" {
			return false
		}
		if len(q.Criteria) == 0 {
			return true
		}
		_, ok := q.Criteria[a.Choice]
		return ok
	}
	return false
}

func unit(f float64) bool { return !math.IsNaN(f) && !math.IsInf(f, 0) && f >= 0 && f <= 1 }
