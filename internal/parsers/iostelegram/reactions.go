package iostelegram

import (
	"fmt"
	"strconv"

	"github.com/rbenzing/minutiae/internal/decode/postbox"
)

// The reaction mapping (design 4.8, 6.7, rulings Q4, Q16, T2d, F4, PL1).
const (
	classReactions        = "ReactionsMessageAttribute"
	classPendingReactions = "PendingReactionsMessageAttribute"
	pendingLocalNotSent   = "local-not-sent"
)

// reactionLists are the three site-typed arrays of a ReactionsMessageAttribute and the raw list each gives.
var reactionLists = [...]struct{ key, name string }{
	{"r", "reactions_results"}, {"rp", "reactions_recent"}, {"tp", "reactions_top"},
}

// reactionsOut is what one ReactionsMessageAttribute gives: its three lists and the raw keys of its two bools.
type reactionsOut struct {
	lists [len(reactionLists)]siteList
	bools map[string]any
}

// reactionsRaw states the reactions (design 6.7): from a ReactionsMessageAttribute, raw.reactions_results ({value or
// value_state, count, chosen_order}), raw.reactions_recent ({value, peer, large, unseen, mine, time, time_unit}) and
// raw.reactions_top ({peer, count, top, mine, anonymous}), each read as its site's class (siteItems), cut at maxItems
// with <list>_total and <list>_truncated, and raw.reactions_can_view_list (vl) and raw.reactions_is_tags (tg); from a
// PendingReactionsMessageAttribute, raw.pending_reactions ({index, element_hash_state}: the value is a field object the
// app decodes through a closure, never mapped, ruling T2d) with raw.pending_state local-not-sent, never merged into the
// results. An attribute not decoded, or a list the view cannot give, is raw.reactions_state (or
// pending_reactions_state) undecided; two that differ are conflict; either way nothing of them is listed. The copies
// the typed lookup of each array key saw are raw.<list>_value_flags (reactions_results, reactions_recent,
// reactions_top, pending_reactions). A peer is an
// address (peerInto); no reaction peer becomes a participant. The error is a refused budget (plan 4I6c ruling T11b).
func reactionsRaw(raw map[string]any, attrs []item, s siteTable, j joins) error {
	lf := listFlags{}
	r, st, ok, err := siteAttrs(attrs, classReactions, func(o postbox.Object, whole bool) (reactionsOut, string, string, error) {
		return reactionsOf(o, s, j, whole, lf)
	})
	if err != nil {
		return err
	}
	switch {
	case !ok:
	case st != "":
		raw["reactions_state"] = st
	default:
		for i, l := range r.lists {
			l.put(raw, reactionLists[i].name, maxItems)
		}
		for k, v := range r.bools {
			raw[k] = v
		}
	}
	p, st, ok, err := siteAttrs(attrs, classPendingReactions, func(o postbox.Object, whole bool) (siteList, string, string, error) {
		l, err := siteItems(o, classPendingReactions, "reac", s, maxItems, whole, func(postbox.Object, *keyReader) {})
		if err != nil {
			return siteList{}, "", "", err
		}
		lf["pending_reactions"] |= l.flags
		l.present = true // an attribute without the array states a total of 0
		return l, l.digest, l.state, nil
	})
	if err != nil {
		return err
	}
	switch {
	case !ok:
	case st != "":
		raw["pending_reactions_state"] = st
	default:
		p.put(raw, "pending_reactions", maxItems)
		raw["pending_state"] = pendingLocalNotSent
	}
	lf.put(raw)
	return nil
}

// reactionsOf reads one ReactionsMessageAttribute: its three lists (an absent key gives no list), their array keys'
// flags gathered in lf, and its two bools, one the view cannot give stating <name>_state; the first list the view
// cannot give bars the attribute (the lists after it are not read). The digest covers the lists and the bools. The
// error is a refused budget (plan 4I6c ruling T11b).
func reactionsOf(o postbox.Object, s siteTable, j joins, whole bool, lf listFlags) (reactionsOut, string, string, error) {
	var out reactionsOut
	build := [len(reactionLists)]siteBuild{
		reactionResultOf,
		func(el postbox.Object, k *keyReader) { reactionRecentOf(el, k, j) },
		func(el postbox.Object, k *keyReader) { reactionTopOf(el, k, j) },
	}
	digest := ""
	for i, l := range reactionLists {
		var err error
		if out.lists[i], err = siteItems(o, classReactions, l.key, s, maxItems, whole, build[i]); err != nil {
			return reactionsOut{}, "", "", err
		}
		lf[l.name] |= out.lists[i].flags
		if st := out.lists[i].state; st != "" {
			return reactionsOut{}, "", st, nil
		}
		digest += strconv.FormatBool(out.lists[i].present) + ":" + out.lists[i].digest + "|"
	}
	out.bools = map[string]any{}
	k := &keyReader{out: out.bools} // the bools' value_flags are not stated (no entry holds them)
	for _, f := range [...]struct{ key, name string }{{"vl", "reactions_can_view_list"}, {"tg", "reactions_is_tags"}} {
		if v, ok := k.get(o, f.key, postbox.TBool, f.name); ok {
			out.bools[f.name] = v.Int != 0
		}
	}
	if k.err != nil {
		return reactionsOut{}, "", "", fmt.Errorf("the %s: %w", classReactions, k.err)
	}
	digest += fmt.Sprint(out.bools) // fmt prints maps in key order
	return out, digest, "", nil
}

// reactionValue states a reaction's value (design 4.8): emoji:<v cleaned> for v, paid when star is there, else
// custom:<cfid>, the first key present deciding; a key the view cannot give is value_state conflict or undecided; no
// key of them is value_state undecided.
func reactionValue(el postbox.Object, k *keyReader) {
	e := k.out
	for _, key := range [...]struct {
		key string
		t   postbox.Type
	}{{"v", postbox.TString}, {"star", postbox.TInt64}, {"cfid", postbox.TInt64}} {
		f, st, ok := k.typed(el, key.key, key.t)
		switch {
		case k.err != nil:
			return
		case st != "":
			e["value_state"] = st
			return
		case !ok:
			continue
		case key.key == "v":
			e["value"] = "emoji:" + cleanInto(e, "value", f.Bytes, maxName)
		case key.key == "star":
			e["value"] = "paid"
		default:
			e["value"] = "custom:" + strconv.FormatInt(f.Int, 10)
		}
		return
	}
	e["value_state"] = fieldUndecided
}

// reactionResultOf maps one MessageReaction: its value, count (c) and chosen order (cord, else the legacy s; a key
// the view cannot give is chosen_order_state).
func reactionResultOf(el postbox.Object, k *keyReader) {
	reactionValue(el, k)
	if c, ok := k.get(el, "c", postbox.TInt32, "count"); ok {
		k.out["count"] = c.Int
	}
	f, st, ok := k.typed(el, "cord", postbox.TInt32)
	if !ok && st == "" && k.err == nil {
		f, st, ok = k.typed(el, "s", postbox.TInt32)
	}
	switch {
	case k.err != nil:
	case ok:
		k.out["chosen_order"] = f.Int
	case st != "":
		k.out["chosen_order_state"] = st
	}
}

// reactionRecentOf maps one ReactionsMessageAttribute.RecentPeer: its value, peer (p, an address), large (l), unseen
// (u), mine (my) and time (ts as stored with time_unit from facts.tsv: raw only, never a record time, ruling Q16).
func reactionRecentOf(el postbox.Object, k *keyReader, j joins) {
	reactionValue(el, k)
	if p, ok := k.get(el, "p", postbox.TInt64, "peer"); ok {
		k.keep(peerInto(k.out, "peer", "peer", p.Int, j))
	}
	for _, f := range [...]struct{ key, name string }{{"l", "large"}, {"u", "unseen"}, {"my", "mine"}} {
		if v, ok := k.get(el, f.key, postbox.TInt32, f.name); ok {
			k.out[f.name] = v.Int != 0
		}
	}
	if ts, ok := k.get(el, "ts", postbox.TInt32, "time"); ok {
		k.out["time"], k.out["time_unit"] = ts.Int, unitReactionTime
	}
}

// reactionTopOf maps one ReactionsMessageAttribute.TopPeer (a paid top sender): peer (p, an address), count (c), top
// (t), mine (m) and anonymous (anon).
func reactionTopOf(el postbox.Object, k *keyReader, j joins) {
	if p, ok := k.get(el, "p", postbox.TInt64, "peer"); ok {
		k.keep(peerInto(k.out, "peer", "peer", p.Int, j))
	}
	if c, ok := k.get(el, "c", postbox.TInt32, "count"); ok {
		k.out["count"] = c.Int
	}
	for _, f := range [...]struct{ key, name string }{{"t", "top"}, {"m", "mine"}, {"anon", "anonymous"}} {
		if v, ok := k.get(el, f.key, postbox.TBool, f.name); ok {
			k.out[f.name] = v.Int != 0
		}
	}
}
