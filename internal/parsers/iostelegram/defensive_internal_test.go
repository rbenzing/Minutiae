package iostelegram

import (
	"testing"

	"github.com/rbenzing/minutiae/internal/decode/postbox"
)

// TestTelegramIOSDefensiveUndecidedStates (plan 4I6c ruling T11c, FR1 of the T11b review): a refused budget is fatal
// (plan 4I6c ruling T11b), so the undecided word of these keys is only for a view that cannot give the key or element for a
// reason other than the budget, which no stored value is known to produce (a seek past the step budget, a recovered
// decoder panic). The branches are kept, so such a read stays stated, never silently absent; each is reached here
// through the decoder's documented non-budget answers: FindTyped of a zero Object is Undecided with no error, and Elem
// of a field with no view is ErrInternal.
func TestTelegramIOSDefensiveUndecidedStates(t *testing.T) {
	var zero postbox.Object
	dc := detailCtx{}
	for _, c := range []struct {
		name string
		run  func(k *keyReader)
		keys []string // each must be <key> undecided
	}{
		{"poll keys", func(k *keyReader) {
			if _, err := pollDetail(zero, dc, k); err != nil {
				t.Fatalf("poll detail: %v", err)
			}
		}, []string{"poll_id_state", "public_state", "options_total_state", "question_state"}},
		{"poll option voters", func(k *keyReader) { voterKeys(zero, k) }, []string{"voters_count_state"}},
		{"poll recent voters", func(k *keyReader) { recentVoters(zero, dc, k) }, []string{"recent_voters_total_state"}},
		{"image", func(k *keyReader) { imageDetail(zero, dc, k) }, []string{"image_id_state"}},
		{"map", func(k *keyReader) { mapDetail(zero, dc, k) }, []string{"accuracy_m_state", "venue_state"}},
		{"reaction", func(k *keyReader) { reactionResultOf(zero, k) }, []string{"chosen_order_state"}},
	} {
		k := &keyReader{out: map[string]any{}}
		c.run(k)
		if k.err != nil {
			t.Errorf("%s: error %v; a non-budget answer is no error", c.name, k.err)
		}
		for _, key := range c.keys {
			if got := k.out[key]; got != fieldUndecided {
				t.Errorf("%s: %s = %v, want %q (out %v)", c.name, key, got, fieldUndecided, k.out)
			}
		}
	}

	// an element the view cannot give (Elem with no view: ErrInternal) stops a list with no error: the list owner
	// states options_total_state or recent_voters_total_state undecided
	arr := postbox.Field{Key: "os", Type: postbox.TObjectArray, Count: 1}
	if _, failed, err := elemOf(arr, 0); !failed || err != nil {
		t.Errorf("elemOf with no view: failed %v, error %v; want failed and no error", failed, err)
	}
	total, stopped, err := siteElems(arr, classPoll, siteTable{}, arr.Count, func(int, postbox.Object, string) error {
		t.Error("an element the view cannot give was visited")
		return nil
	})
	if total != 1 || !stopped || err != nil {
		t.Errorf("siteElems with no view: total %d, stopped %v, error %v; want 1, stopped, no error", total, stopped, err)
	}
}
