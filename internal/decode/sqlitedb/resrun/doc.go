// Package resrun is the typed residue runner (plan 4I6d): it runs a parser's
// parse.ResidueMapping values on the live view of a database bundle and hands
// every finding to the host's parse.RecoveryEmitter with the facts of the live
// cell that holds it (origin parse.OriginLiveStructure).
//
// The location of a finding is the host's, not the mapping's: the runner
// resolves every finding's table, column, rowid and blob offset in its own
// view, and a finding that does not resolve is skipped, never stamped. The
// method table (the base confidence of each residue method) lives here, so
// that the runner and its confidence rule sit inside the ".recover" identity
// of every parser that declares residue mappings, and of no other parser.
//
// It is a decode-class package: it works on values, imports no case code,
// never stamps recovery facts on a record (the host does, from the
// RecoveredFacts) and never emits a live record.
package resrun
