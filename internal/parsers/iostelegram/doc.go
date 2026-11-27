// Package iostelegram is the iOS Telegram parser, ios.telegram (plan 4I6, Stage A: plaintext Postbox stores). It gates
// the store's header before anything opens it (design 5: plaintext, the SQLCipher plaintext-header shape, or
// undecided, which is never parsed), checks the Postbox signature and version, labels the store from its place and
// container metadata, and states the store in notes.
package iostelegram
