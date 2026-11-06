// Package scenariorelease owns campaign release rules, independently of runtime state.
package scenariorelease

import (
	"fmt"
	"sort"
)

type Mode string

const (
	Auto        Mode = "auto"
	ForceOpen   Mode = "force_open"
	ForceClosed Mode = "force_closed"
)

type Rule struct {
	Mode          Mode     `json:"mode"`
	Prerequisites []string `json:"prerequisite_revision_ids"`
}

func (r Rule) Normalized() Rule {
	if r.Mode == "" {
		r.Mode = Auto
	}
	r.Prerequisites = append([]string{}, r.Prerequisites...)
	sort.Strings(r.Prerequisites)
	return r
}

type Scenario struct {
	RevisionID string `json:"revision_id"`
	Rule       Rule   `json:"release"`
}
type Invalid struct{ Message string }

func (e *Invalid) Error() string       { return e.Message }
func (e *Invalid) UserMessage() string { return e.Message }
func Validate(scenarios []Scenario) error {
	if len(scenarios) == 0 {
		return &Invalid{"请至少保留一道赛题"}
	}
	rules := map[string]Rule{}
	for _, s := range scenarios {
		if s.RevisionID == "" {
			return &Invalid{"赛题版本不能为空"}
		}
		if _, ok := rules[s.RevisionID]; ok {
			return &Invalid{"赛题版本重复"}
		}
		r := s.Rule.Normalized()
		if r.Mode != Auto && r.Mode != ForceOpen && r.Mode != ForceClosed {
			return &Invalid{"发布模式无效"}
		}
		rules[s.RevisionID] = r
	}
	state := map[string]int{}
	var visit func(string) error
	visit = func(id string) error {
		if state[id] == 1 {
			return &Invalid{fmt.Sprintf("前置赛题存在循环：%s", id)}
		}
		if state[id] == 2 {
			return nil
		}
		state[id] = 1
		seen := map[string]bool{}
		for _, pre := range rules[id].Prerequisites {
			if pre == id || seen[pre] {
				return &Invalid{"前置赛题不能是自己，也不能重复"}
			}
			seen[pre] = true
			if _, ok := rules[pre]; !ok {
				return &Invalid{"前置赛题必须属于本场比赛当前赛题名单"}
			}
			if err := visit(pre); err != nil {
				return err
			}
		}
		state[id] = 2
		return nil
	}
	for _, s := range scenarios {
		if err := visit(s.RevisionID); err != nil {
			return err
		}
	}
	return nil
}

type Decision struct {
	Closing   bool     `json:"closing"`
	Mode      Mode     `json:"mode"`
	Available bool     `json:"available"`
	Reason    string   `json:"reason"`
	Missing   []string `json:"missing_prerequisite_revision_ids"`
}

func Evaluate(mode Mode, current bool, missing []string) Decision {
	d := Decision{Mode: mode, Missing: append([]string{}, missing...)}
	sort.Strings(d.Missing)
	switch {
	case !current:
		d.Reason = "not_current"
	case mode == ForceClosed:
		d.Reason = "force_closed"
	case mode == ForceOpen:
		d.Available = true
		d.Reason = "force_open"
	case mode == Auto && len(missing) == 0:
		d.Available = true
		d.Reason = "auto"
	case mode == Auto:
		d.Reason = "prerequisites_unsolved"
	default:
		d.Reason = "invalid_policy"
	}
	return d
}

type Locked struct{ Decision Decision }

func (e *Locked) Error() string { return e.UserMessage() }
func (e *Locked) UserMessage() string {
	switch e.Decision.Reason {
	case "force_closed":
		return "管理员已统一关闭此赛题"
	case "prerequisites_unsolved":
		return "请先完成此对局的全部前置赛题"
	default:
		return "赛题当前不可访问，请刷新赛题列表"
	}
}
func (d Decision) Check() error {
	if !d.Available {
		return &Locked{d}
	}
	return nil
}
