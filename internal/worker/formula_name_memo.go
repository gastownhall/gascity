package worker

import "sync"

// formulaNameMemoCap bounds the memo. Past the cap the memo is cleared rather
// than evicted piecemeal, which costs one re-read per live run root and keeps
// the structure trivial.
const formulaNameMemoCap = 1024

// FormulaNameMemo remembers the formula each run root was compiled from, keyed
// by the run root bead id. Compilation stamps gc.formula_name when it creates
// the root and nothing rewrites it, so a verdict stays valid for the life of
// the root; an empty name for a root that was not compiled from a formula is a
// verdict too. A root that cannot be read is not, since it may be reachable on
// a later lookup.
//
// Nothing is remembered about an acting bead: a sling can give the same bead
// another molecule, so its run root and step id are read for every batch.
//
// Usage attribution runs on every controller tick and every prompt, and the
// API builds a fresh Factory per request, so the memo must outlive the
// Factory: a long-lived caller holds one and hands it to each Factory it
// builds through FactoryConfig.FormulaMemo.
//
// A nil memo is valid and derives on every call.
type FormulaNameMemo struct {
	mu      sync.Mutex
	entries map[string]string
}

// NewFormulaNameMemo returns an empty memo.
func NewFormulaNameMemo() *FormulaNameMemo {
	return &FormulaNameMemo{entries: make(map[string]string)}
}

// resolve returns the memoized formula name for the run root id, or runs derive
// and memoizes its verdict. Failures are returned and never cached.
func (m *FormulaNameMemo) resolve(rootID string, derive func() (string, error)) (string, error) {
	if m == nil {
		return derive()
	}
	m.mu.Lock()
	name, ok := m.entries[rootID]
	m.mu.Unlock()
	if ok {
		return name, nil
	}
	name, err := derive()
	if err != nil {
		return "", err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.entries) >= formulaNameMemoCap {
		m.entries = make(map[string]string)
	}
	m.entries[rootID] = name
	return name, nil
}
