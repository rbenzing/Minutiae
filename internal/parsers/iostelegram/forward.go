package iostelegram

import (
	"strconv"

	"github.com/rbenzing/minutiae/internal/decode/postbox"
)

// peerAddress is the address of a packed peer id named in an entry or an attribute (design 10.2, the 4I4 T4 forms):
// user:<id> (namespace 0), chat:<id> (1), channel:<id> (2), with the unpacked id in decimal; "" for .max, a
// non-canonical value and every other namespace (a secret chat's address is its counterparty, which needs its t2 row).
// A namespace-2 peer is channel:<id> until the t2 join of plan Task 8 names a community (as the oracle's typed pass,
// which joins nothing).
func peerAddress(n int64) string {
	p := postbox.SplitPeerID(n)
	if p.Max || !p.Canonical {
		return ""
	}
	id := strconv.FormatInt(p.ID, 10)
	switch p.Namespace {
	case 0:
		return "user:" + id
	case 1:
		return "chat:" + id
	case 2:
		return "channel:" + id
	}
	return ""
}

// forwardRaw states raw.forward of an entry whose forward info was read whole (design 11): author (0 is none) and the
// source peer as addresses, the date with its unit from facts.tsv (raw only, design 10.5), the source message
// {peer, namespace, id}, the author signature cleaned at 1 KiB, the PSA type as an identifier (never cut) and the
// forward flags, each only when its bit was set.
func forwardRaw(raw map[string]any, f *postbox.Forward) {
	out := map[string]any{}
	if f.Author != 0 {
		if a := peerAddress(f.Author); a != "" {
			out["author"] = a
		}
	}
	out["date"] = int64(f.Date)
	out["date_unit"] = unitForwardDate
	if f.Flags&2 != 0 {
		if a := peerAddress(f.SourcePeer); a != "" {
			out["source"] = a
		}
	}
	if f.Flags&4 != 0 {
		sm := map[string]any{"namespace": int64(f.SourceMessage.Namespace), "id": int64(f.SourceMessage.ID)}
		if a := peerAddress(f.SourceMessage.Peer); a != "" {
			sm["peer"] = a
		}
		out["source_message"] = sm
	}
	if f.Flags&8 != 0 {
		out["author_signature"] = cleanInto(raw, "forward.author_signature", f.AuthorSignature, maxName)
	}
	if f.Flags&16 != 0 {
		if s, ok := ident(raw, "forward_psa_type", f.PSAType); ok && s != "" {
			out["psa_type"] = s
		}
	}
	if f.Flags&32 != 0 {
		out["flags"] = int64(f.ForwardFlags)
	}
	raw["forward"] = out
}
