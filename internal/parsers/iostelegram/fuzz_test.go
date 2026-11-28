package iostelegram_test

import (
	"context"
	"errors"
	"testing"

	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/parsers/iostelegram"
	"github.com/rbenzing/minutiae/internal/parsers/parsertest"
)

// fuzzParser is ios.telegram with its own typed refusals accepted (plan "Parse errors"): a store that is not plaintext,
// not a Postbox store or of another version is the documented answer to hostile input, not a contract break. Every
// other error is still refused by parsertest.FuzzParseIOS unless it is one of the reader's typed hostile-input errors.
type fuzzParser struct{ iostelegram.Parser }

func (p fuzzParser) Parse(ctx context.Context, in *parse.Input, out parse.Emitter) error {
	err := p.Parser.Parse(ctx, in, out)
	for _, typed := range []error{
		iostelegram.ErrEncryptedStore, iostelegram.ErrHeaderUndecided, iostelegram.ErrNotSQLite,
		iostelegram.ErrNoMessageTable, iostelegram.ErrSignatureMismatch, iostelegram.ErrUnsupportedVersion,
		iostelegram.ErrVersionUndecided, iostelegram.ErrSignatureUndecided,
	} {
		if errors.Is(err, typed) {
			return nil
		}
	}
	return err
}

// FuzzParseIOSTelegram (design 14) mutates whole stores (and their WAL) at the app path and requires the contract to
// hold: no panic, no refused record, only typed errors. Seeds are tgios-main (main file and -wal), tgios-hostile and
// tgios-deleted; seeds run under go test, go test -fuzz is run by hand.
func FuzzParseIOSTelegram(f *testing.F) {
	for _, v := range []string{"tgios-main", "tgios-hostile", "tgios-deleted"} {
		fx := parsertest.LoadFixture(f, "testdata", v)
		f.Add(fx.Files["db"], fx.Files["wal"])
	}
	f.Fuzz(func(t *testing.T, db, wal []byte) {
		parsertest.FuzzParseIOS(t, fuzzParser{}, appRemote, appLogical, db, wal, nil)
	})
}
