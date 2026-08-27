package rules

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/expr-lang/expr/vm"
)

const stringKind = reflect.String

// Match is the outcome of evaluating a rule set against one request.
type Match struct {
	// Rule is the first rule whose condition returned true, or nil when the
	// request fell through to the default action (or to no action at all).
	Rule *Rule
	// Evaluated counts the rule conditions actually executed for the request.
	Evaluated int
	Status    int
	Location  string
	Headers   [][2]string
	// Fallback is true when the default action produced the redirect.
	Fallback bool
}

// Matched reports whether the request should be redirected.
func (m Match) Matched() bool { return m.Status != 0 }

// RuleID returns the identifier of the rule that produced the redirect.
func (m Match) RuleID() string {
	switch {
	case m.Rule != nil:
		return m.Rule.ID
	case m.Fallback:
		return "default"
	default:
		return ""
	}
}

// Eval runs the rule set against env and returns the first match. Programs run
// on a pooled VM, so a steady-state request performs no heap allocation beyond
// the destination string of a dynamic rule.
func (s *Set) Eval(env *Env) (Match, error) {
	m := Match{}
	machine := vmPool.Get().(*vm.VM)
	defer vmPool.Put(machine)

	for _, r := range s.candidates(env.Host) {
		if r.prefiltered(env) {
			continue
		}
		m.Evaluated++
		out, err := machine.Run(r.program, env)
		if err != nil {
			return m, fmt.Errorf("rule %q: %w", r.ID, err)
		}
		ok, _ := out.(bool)
		if !ok {
			continue
		}
		loc, err := resolveLocation(machine, &r.Action, env)
		if err != nil {
			return m, fmt.Errorf("rule %q: %w", r.ID, err)
		}
		m.Rule = r
		m.Status = r.Action.Status
		m.Location = loc
		m.Headers = r.Action.Headers
		return m, nil
	}

	if s.fallback != nil {
		loc, err := resolveLocation(machine, s.fallback, env)
		if err != nil {
			return m, fmt.Errorf("default action: %w", err)
		}
		m.Fallback = true
		m.Status = s.fallback.Status
		m.Location = loc
		m.Headers = s.fallback.Headers
	}
	return m, nil
}

func resolveLocation(machine *vm.VM, a *Action, env *Env) (string, error) {
	loc := a.Location
	if a.program != nil {
		out, err := machine.Run(a.program, env)
		if err != nil {
			return "", err
		}
		s, ok := out.(string)
		if !ok {
			return "", fmt.Errorf("location expression returned %T, want string", out)
		}
		loc = s
	}
	if !a.PreserveQuery || env.Query == "" {
		return loc, nil
	}
	sep := "?"
	if strings.IndexByte(loc, '?') >= 0 {
		sep = "&"
	}
	var b strings.Builder
	b.Grow(len(loc) + len(env.Query) + 1)
	b.WriteString(loc)
	b.WriteString(sep)
	b.WriteString(env.Query)
	return b.String(), nil
}
