package iostelegram

import "github.com/rbenzing/minutiae/internal/decode/postbox"

// Media detail II (design 4.9, 6.5, G2; plan 4I6b Task 9, rulings T2a, Q16, T5a, T8a, T8c): the flat keys of a webpage
// on the medium's own raw entry, each key read by the app's typed lookup (keyReader). Poll detail is plan 4I6c's
// (ruling T2a): a poll keeps its item part and gets no poll key. Never asked for: the loaded page's image, file and
// story objects (their presence alone is stated: im, fi and stry are never walked), ipd and ip.

const classWebpage = "TelegramMediaWebpage"

// webpageDetail is a TelegramMediaWebpage's detail: webpage_id_namespace and webpage_id of its 12-byte MediaId i
// (webpage_id_state malformed for another length); content_state, the form facts.tsv names for ct (webpage.content.0
// for 0, webpage.content.1 for any other, as the app's reader takes it). A ct the view cannot give, or an absent one,
// is content_state_state (undecided when absent: the app's default is never guessed) and nothing more is read. A
// pending page: pending_url (an identifier, never cut) and pending_date with its unit (facts.tsv, never a record time,
// Q16). A loaded page: url, display_url and type (identifiers, never cut), site_name and author (cut at 1 KiB), title
// and description (cut at 4 KiB, named in the entry's text_flags), duration with its unit (Q16), and has_image,
// has_file and has_story, the presence of im, fi and stry.
func webpageDetail(o postbox.Object, _ detailCtx, k *keyReader) {
	if f, ok := k.get(o, "i", postbox.TBytes, "webpage_id"); ok {
		if id, err := postbox.ParseMediaID(f.Bytes); err != nil {
			k.out["webpage_id_state"] = stateMalformed
		} else {
			k.out["webpage_id_namespace"], k.out["webpage_id"] = int64(id.Namespace), id.ID
		}
	}
	ct, ok := k.get(o, "ct", postbox.TInt32, "content_state")
	if !ok {
		if _, stated := k.out["content_state_state"]; !stated {
			k.out["content_state_state"] = fieldUndecided
		}
		return
	}
	if ct.Int == 0 {
		k.out["content_state"] = webpageContent0
		identKey(k, o, "pendingUrl", "pending_url")
		if d, ok := k.get(o, "pendingDate", postbox.TInt32, "pending_date"); ok {
			k.out["pending_date"], k.out["pending_date_unit"] = d.Int, unitWebpagePendingDate
		}
		return
	}
	k.out["content_state"] = webpageContent1
	identKey(k, o, "u", "url")
	identKey(k, o, "d", "display_url")
	identKey(k, o, "ty", "type")
	textKey(k, o, "ws", "site_name", maxName)
	textKey(k, o, "ti", "title", maxText)
	textKey(k, o, "tx", "description", maxText)
	textKey(k, o, "au", "author", maxName)
	if du, ok := k.get(o, "du", postbox.TInt32, "duration"); ok {
		k.out["duration"], k.out["duration_unit"] = du.Int, unitWebpageDuration
	}
	presentKey(k, o, "im", "has_image")
	presentKey(k, o, "fi", "has_file")
	presentKey(k, o, "stry", "has_story")
}
