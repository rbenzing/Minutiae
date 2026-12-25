package media

import (
	"testing"

	"github.com/rbenzing/minutiae/internal/recordtypes/common"
)

func TestOptionalTextsAreNeverEmpty(t *testing.T) {
	if got := common.EmptyableStrings(&schema); len(got) != 0 {
		t.Errorf("fields that accept an empty string: %v", got)
	}
}
