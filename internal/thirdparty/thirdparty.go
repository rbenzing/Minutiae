// Package thirdparty holds the notices of the software and data of others that are part of the program.
package thirdparty

import _ "embed" // the notices

// notices is written by "go run ./tools/notices -write"; TestNoticesAreCurrent compares it with what is linked in.
//
//go:embed notices.txt
var notices string

// Notices returns the license texts and copyright notices that have to go with a copy of the program.
func Notices() string { return notices }
