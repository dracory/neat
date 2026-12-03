package query

import "sync"

// debugConfigMu protects DBConfig.Debug while it is mutated at runtime.
// DBConfig is shared by multiple Query instances, so the per-query debugMu
// cannot protect that field on its own.
var debugConfigMu sync.RWMutex

// EnableDebug enables debug mode at runtime, allowing detailed SQL error messages.
// This is thread-safe and can be called while the application is running.
func (q *Query) EnableDebug() {
	q.debugMu.Lock()
	q.debugState = true
	q.debugMu.Unlock()

	if q.dbConfig != nil {
		debugConfigMu.Lock()
		q.dbConfig.Debug = true
		debugConfigMu.Unlock()
	}
}

// DisableDebug disables debug mode at runtime, sanitizing SQL error messages.
// This is thread-safe and can be called while the application is running.
func (q *Query) DisableDebug() {
	q.debugMu.Lock()
	q.debugState = false
	q.debugMu.Unlock()

	if q.dbConfig != nil {
		debugConfigMu.Lock()
		q.dbConfig.Debug = false
		debugConfigMu.Unlock()
	}
}

// IsDebug returns true if debug mode is enabled.
// This checks both the runtime debug state and the dbConfig.Debug setting.
func (q *Query) IsDebug() bool {
	q.debugMu.RLock()
	debugState := q.debugState
	q.debugMu.RUnlock()
	if debugState {
		return true
	}
	if q.dbConfig != nil {
		debugConfigMu.RLock()
		configDebug := q.dbConfig.Debug
		debugConfigMu.RUnlock()
		return configDebug
	}
	return false
}
