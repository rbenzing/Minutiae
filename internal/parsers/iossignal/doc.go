// Package iossignal is the ios.signal parser: messages, calls and contacts of the decrypted database of Signal for iOS
// (signal.sqlite), as "sqlite decrypt" writes it. It works on values only: it imports no case code and links no file.
// The layout was read in the published source of the app; no database of a real device was available
// (docs/limitations/parsers.md).
package iossignal
