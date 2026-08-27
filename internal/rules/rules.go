package rules

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/expr-lang/expr"
	"github.com/expr-lang/expr/ast"
	"github.com/expr-lang/expr/parser"
	"github.com/expr-lang/expr/vm"
)

// Spec is the declarative form of a rule, as loaded from configuration.
type Spec struct {
	ID   string `yaml:"id" json:"id"`
	When string `yaml:"when" json:"when"`
	// Hosts, Prefix and Methods are optional native prefilters. They are
	// matched with plain string comparisons before the expression runs, so a
	// non-applicable rule never enters the VM.
	Hosts   []string   `yaml:"hosts" json:"hosts"`
	Prefix  string     `yaml:"prefix" json:"prefix"`
	Methods []string   `yaml:"methods" json:"methods"`
	Action  ActionSpec `yaml:"action" json:"action"`
}

// ActionSpec is the declarative form of the redirect emitted by a rule.
type ActionSpec struct {
	Status        int               `yaml:"status" json:"status"`
	Location      string            `yaml:"location" json:"location"`
	LocationExpr  string            `yaml:"location_expr" json:"location_expr"`
	PreserveQuery bool              `yaml:"preserve_query" json:"preserve_query"`
	Headers       map[string]string `yaml:"headers" json:"headers"`
}

// File is the on-disk rule document.
type File struct {
	Rules   []Spec      `yaml:"rules" json:"rules"`
	Default *ActionSpec `yaml:"default" json:"default"`
}

// Action is a compiled redirect action.
type Action struct {
	Status        int
	Location      string
	PreserveQuery bool
	Headers       [][2]string

	program *vm.Program
}

// Dynamic reports whether the destination is computed per request.
func (a *Action) Dynamic() bool { return a.program != nil }

// Rule is a compiled rule.
type Rule struct {
	ID       string
	Index    int
	Action   Action
	NeedsGeo bool

	program *vm.Program
	hosts   []string
	prefix  string
	methods []string
}

// prefiltered reports whether the rule can be skipped without running its
// expression, based on the cheap native matchers.
func (r *Rule) prefiltered(env *Env) bool {
	if r.prefix != "" && !strings.HasPrefix(env.Path, r.prefix) {
		return true
	}
	if len(r.methods) == 0 {
		return false
	}
	for _, m := range r.methods {
		if m == env.Method {
			return false
		}
	}
	return true
}

// Set is an immutable, compiled rule set. It is safe for concurrent use and is
// swapped atomically on reload.
type Set struct {
	rules    []*Rule
	byHost   map[string][]*Rule
	global   []*Rule
	fallback *Action

	// Hosts matched by a wildcard pattern are resolved once and memoized, so
	// pattern matching happens at most once per distinct Host header.
	hasWildcard bool
	wildCache   sync.Map
	wildCount   atomic.Int64

	// NeedsGeo is true when any rule references `geo`, which is what lets the
	// server skip the GeoIP lookup entirely for geo-free rule sets.
	NeedsGeo bool
}

// Len returns the number of compiled rules.
func (s *Set) Len() int { return len(s.rules) }

// Rules returns the compiled rules in declaration order.
func (s *Set) Rules() []*Rule { return s.rules }

// Fallback returns the default action, or nil when unset.
func (s *Set) Fallback() *Action { return s.fallback }

// Compile validates and compiles a rule document. Every expression is compiled
// once, against the typed Env, so evaluation is pure bytecode with no runtime
// type resolution.
func Compile(f *File) (*Set, error) {
	set := &Set{byHost: make(map[string][]*Rule)}
	env := &Env{}

	for i := range f.Rules {
		spec := &f.Rules[i]
		if strings.TrimSpace(spec.When) == "" {
			return nil, fmt.Errorf("rule %d (%q): `when` is required", i, spec.ID)
		}
		id := spec.ID
		if id == "" {
			id = fmt.Sprintf("rule-%d", i)
		}
		prog, err := expr.Compile(spec.When,
			expr.Env(env),
			expr.AsBool(),
			expr.Optimize(true),
		)
		if err != nil {
			return nil, fmt.Errorf("rule %q: compiling `when`: %w", id, err)
		}
		action, actionGeo, err := compileAction(&spec.Action, env)
		if err != nil {
			return nil, fmt.Errorf("rule %q: %w", id, err)
		}
		usesGeo, err := referencesGeo(spec.When)
		if err != nil {
			return nil, fmt.Errorf("rule %q: %w", id, err)
		}
		r := &Rule{
			ID:       id,
			Index:    i,
			Action:   *action,
			NeedsGeo: usesGeo || actionGeo,
			program:  prog,
			hosts:    normalizeHosts(spec.Hosts),
			prefix:   spec.Prefix,
			methods:  normalizeMethods(spec.Methods),
		}
		set.rules = append(set.rules, r)
		set.NeedsGeo = set.NeedsGeo || r.NeedsGeo
	}

	if f.Default != nil {
		action, _, err := compileAction(f.Default, env)
		if err != nil {
			return nil, fmt.Errorf("default action: %w", err)
		}
		set.fallback = action
	}

	set.index()
	return set, nil
}

func compileAction(spec *ActionSpec, env *Env) (*Action, bool, error) {
	a := &Action{
		Status:        spec.Status,
		Location:      spec.Location,
		PreserveQuery: spec.PreserveQuery,
	}
	if a.Status == 0 {
		a.Status = 302
	}
	if a.Status < 300 || a.Status > 399 {
		return nil, false, fmt.Errorf("action status %d is not a 3xx redirect", a.Status)
	}
	if spec.Location == "" && spec.LocationExpr == "" {
		return nil, false, fmt.Errorf("action requires `location` or `location_expr`")
	}
	if spec.Location != "" && spec.LocationExpr != "" {
		return nil, false, fmt.Errorf("action cannot set both `location` and `location_expr`")
	}
	for k, v := range spec.Headers {
		a.Headers = append(a.Headers, [2]string{k, v})
	}
	if spec.LocationExpr == "" {
		return a, false, nil
	}
	prog, err := expr.Compile(spec.LocationExpr,
		expr.Env(env),
		expr.AsKind(stringKind),
		expr.Optimize(true),
	)
	if err != nil {
		return nil, false, fmt.Errorf("compiling `location_expr`: %w", err)
	}
	a.program = prog
	usesGeo, err := referencesGeo(spec.LocationExpr)
	if err != nil {
		return nil, false, err
	}
	return a, usesGeo, nil
}

// index precomputes, for every host mentioned by a host-scoped rule, the
// ordered slice of rules that can match it. Requests for such hosts skip
// non-applicable rules without any per-request filtering work.
func (s *Set) index() {
	hosts := make(map[string]struct{})
	for _, r := range s.rules {
		for _, h := range r.hosts {
			if strings.HasPrefix(h, "*.") {
				s.hasWildcard = true
				continue
			}
			hosts[h] = struct{}{}
		}
		if len(r.hosts) == 0 {
			s.global = append(s.global, r)
		}
	}
	for h := range hosts {
		s.byHost[h] = s.mergeFor(h)
	}
}

func (s *Set) candidates(host string) []*Rule {
	if len(s.byHost) == 0 && !s.hasWildcard {
		return s.global
	}
	h := stripPort(host)
	if rs, ok := s.byHost[h]; ok {
		return rs
	}
	if !s.hasWildcard {
		return s.global
	}
	if rs, ok := s.wildCache.Load(h); ok {
		return rs.([]*Rule)
	}
	rs := s.mergeFor(h)
	// Cap the memo table so a hostile Host header cannot grow it without bound.
	if s.wildCount.Load() < maxWildcardCacheEntries {
		if _, loaded := s.wildCache.LoadOrStore(h, rs); !loaded {
			s.wildCount.Add(1)
		}
	}
	return rs
}

func (s *Set) mergeFor(host string) []*Rule {
	merged := make([]*Rule, 0, len(s.rules))
	for _, r := range s.rules {
		if len(r.hosts) == 0 || matchHost(r.hosts, host) {
			merged = append(merged, r)
		}
	}
	return merged
}

const maxWildcardCacheEntries = 4096

func matchHost(hosts []string, host string) bool {
	for _, h := range hosts {
		if h == host {
			return true
		}
		// "*.example.com" matches any single- or multi-label subdomain.
		if strings.HasPrefix(h, "*.") && strings.HasSuffix(host, h[1:]) {
			return true
		}
	}
	return false
}

func normalizeHosts(hosts []string) []string {
	if len(hosts) == 0 {
		return nil
	}
	out := make([]string, 0, len(hosts))
	for _, h := range hosts {
		h = strings.ToLower(strings.TrimSpace(h))
		if h != "" {
			out = append(out, h)
		}
	}
	return out
}

func normalizeMethods(methods []string) []string {
	if len(methods) == 0 {
		return nil
	}
	out := make([]string, 0, len(methods))
	for _, m := range methods {
		m = strings.ToUpper(strings.TrimSpace(m))
		if m != "" {
			out = append(out, m)
		}
	}
	return out
}

func stripPort(host string) string {
	if i := strings.LastIndexByte(host, ':'); i >= 0 && !strings.HasSuffix(host, "]") {
		if j := strings.IndexByte(host, ']'); j == -1 || i > j {
			host = host[:i]
		}
	}
	return strings.ToLower(host)
}

// referencesGeo reports whether an expression reads the `geo` variable.
func referencesGeo(source string) (bool, error) {
	tree, err := parser.Parse(source)
	if err != nil {
		return false, err
	}
	found := false
	ast.Walk(&tree.Node, visitor(func(n *ast.Node) {
		if id, ok := (*n).(*ast.IdentifierNode); ok && id.Value == "geo" {
			found = true
		}
	}))
	return found, nil
}

type visitor func(*ast.Node)

func (v visitor) Visit(node *ast.Node) { v(node) }

var vmPool = sync.Pool{New: func() any { return &vm.VM{} }}
