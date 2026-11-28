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

// peerInto states the peer packed as n under role in m (ruling T7d): m[role] is its address; a peer without one keeps
// its packed id in m[<role>_packed] with the key's peer-state words: <p>_state max or non-canonical, or for a canonical
// peer of a namespace with no address form <p>_namespace_label from facts.tsv, else <p>_state unknown-namespace (T5p);
// <p> is role+"_peer", or "peer" when role is "peer".
func peerInto(m map[string]any, role string, n int64) {
	if a := peerAddress(n); a != "" {
		m[role] = a
		return
	}
	p := role + "_peer"
	if role == "peer" {
		p = "peer"
	}
	m[role+"_packed"] = n
	sp := postbox.SplitPeerID(n)
	switch {
	case sp.Max:
		m[p+"_state"] = peerMax
	case !sp.Canonical:
		m[p+"_state"] = peerNonCanon
	default:
		if l := peerNamespaceLabel(sp.Namespace); l != "" {
			m[p+"_namespace_label"] = l
		} else {
			m[p+"_state"] = peerUnknownNS
		}
	}
}

// forwardRaw states raw.forward of an entry whose forward info was read whole (design 11): author (0 is none) and the
// source peer as addresses, the date with its unit from facts.tsv (raw only, design 10.5), the source message
// {peer, namespace, id}, the author signature cleaned at 1 KiB, the PSA type as an identifier (never cut) and the
// forward flags, each only when its bit was set; a peer without an address keeps its packed id (peerInto).
func forwardRaw(raw map[string]any, f *postbox.Forward) {
	out := map[string]any{}
	if f.Author != 0 {
		peerInto(out, "author", f.Author)
	}
	out["date"] = int64(f.Date)
	out["date_unit"] = unitForwardDate
	if f.Flags&2 != 0 {
		peerInto(out, "source", f.SourcePeer)
	}
	if f.Flags&4 != 0 {
		sm := map[string]any{"namespace": int64(f.SourceMessage.Namespace), "id": int64(f.SourceMessage.ID)}
		peerInto(sm, "peer", f.SourceMessage.Peer)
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
