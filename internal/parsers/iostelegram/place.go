package iostelegram

import "strings"

// place says where a Postbox store was found (design 9.1, plan 4I6 Task 6): in an extracted app group container, in
// the backup domain of the app's group, or nowhere the primary globs name (reached only through parse run --artifact
// or a parse plan --scan candidate). The zero value is placeOther, so an unclassified path is never trusted as the
// app's.
type place uint8

const (
	placeOther place = iota
	placeAppGroup
	placeDomain
)

// The path facts of the app (design 4.1, 9.1): the app group's container (the 4I2 appGroupRoot) or its backup domain
// (Q9, the domain naming from memory), then telegram-data/account-<id>/postbox/db/db_sqlite.
const (
	appGroupRoot   = "ios:HomeDomain/Containers/Shared/AppGroup/"
	domainTelegram = "AppDomainGroup-group.ph.telegra.Telegraph"
	metaName       = ".com.apple.mobile_container_manager.metadata.plist"
	metaIDTelegram = "group.ph.telegra.Telegraph"

	dataDir       = "telegram-data/"
	accountPrefix = "account-"
	storeTail     = "/postbox/db/db_sqlite"
	// maxAccountDigits bounds the account directory's number: the app writes the decimal of a UInt64 record id
	// (design 4.1), at most 20 digits.
	maxAccountDigits = 20
)

// The values of the note account that are not digits (plan "Notes, warnings, reasons").
const (
	accountUndecided = "undecided" // an account-<x> directory whose <x> is not 1 to 20 ASCII digits
	accountUnknown   = "unknown"   // away from the app path: the path says nothing of the account
)

// The values of the note place.
const (
	placeNoteAppGroup = "app_group"
	placeNoteDomain   = "backup_domain"
	placeNoteOther    = "other"
)

// dbPlace is the classification of a primary's logical path. Account is the digit string of the account directory as
// written, "undecided", or "" at placeOther. Container is the app group container ("ios:HomeDomain/Containers/Shared/
// AppGroup/<id>") or the backup domain ("ios:<domain>"), "" at placeOther.
type dbPlace struct {
	Place     place
	Account   string
	Container string
}

// classifyPlace restates the two primary globs byte-exact: the store lies at telegram-data/account-<x>/postbox/db/
// db_sqlite directly under one app group container or directly under the backup domain, never deeper. account-*
// cannot match accounts-metadata (the separator after "account" is "-"), and a companion (-wal, -journal, -shm) never
// ends in db_sqlite, so it is never a primary (4I-R21).
func classifyPlace(logical string) dbPlace {
	var p dbPlace
	var rest string
	if r, ok := strings.CutPrefix(logical, appGroupRoot); ok {
		id, tail, ok := strings.Cut(r, "/")
		if !ok || id == "" {
			return dbPlace{}
		}
		p, rest = dbPlace{Place: placeAppGroup, Container: appGroupRoot + id}, tail
	} else if r, ok := strings.CutPrefix(logical, "ios:"+domainTelegram+"/"); ok {
		p, rest = dbPlace{Place: placeDomain, Container: "ios:" + domainTelegram}, r
	} else {
		return dbPlace{}
	}
	r, ok := strings.CutPrefix(rest, dataDir)
	if !ok {
		return dbPlace{}
	}
	r, ok = strings.CutSuffix(r, storeTail)
	if !ok {
		return dbPlace{}
	}
	id, ok := strings.CutPrefix(r, accountPrefix)
	if !ok || strings.Contains(id, "/") {
		return dbPlace{}
	}
	p.Account = accountUndecided
	if isDigits(id, maxAccountDigits) {
		p.Account = id
	}
	return p
}

// app says the place names the app's store: every refusal there is loud (design 9.2).
func (p dbPlace) app() bool { return p.Place != placeOther }

// note is the value of the note place.
func (p dbPlace) note() string {
	switch p.Place {
	case placeAppGroup:
		return placeNoteAppGroup
	case placeDomain:
		return placeNoteDomain
	}
	return placeNoteOther
}

// accountNote is the value of the note account: the digits, undecided, or unknown away from the app path.
func (p dbPlace) accountNote() string {
	if p.Account == "" {
		return accountUnknown
	}
	return p.Account
}

// isDigits says s is 1 to maxLen ASCII digits, no sign, no other character.
func isDigits(s string, maxLen int) bool {
	if len(s) < 1 || len(s) > maxLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
