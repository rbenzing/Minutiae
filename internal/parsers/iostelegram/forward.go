package iostelegram

import (
	"github.com/rbenzing/minutiae/internal/decode/postbox"
)

// peerInto states the peer packed as n under role in m (ruling T7d): m[role] is its address (a namespace-2 peer names
// its class from its t2 row, design 10.2; the typed pass joins nothing and says channel:); a peer without one keeps
// its packed id in m[<role>_packed] with the key's peer-state words under the prefix p: <p>_state max or
// non-canonical, or for a canonical peer of a namespace with no address form <p>_namespace_label from facts.tsv, else
// <p>_state unknown-namespace (T5p). A namespace-2 address whose class the t2 join cannot give states <p>_class_state
// beside it (rulings T8b, T8d). p is role+"_peer" for a peer named in a role ("author_peer"), "peer" for the peer
// itself and the role for a key that is itself the peer (an option's added_by, plan 4I6c Task 10). The error is a
// refused budget of the t2 join (plan 4I6c ruling T11b), with nothing stated.
func peerInto(m map[string]any, role, p string, n int64, j joins) error {
	a, st, err := j.addr(n)
	switch {
	case err != nil:
		return err
	case a != "":
		m[role] = a
		if st != "" {
			m[p+"_class_state"] = st // a namespace-2 class the t2 join cannot give (rulings T8b, T8d)
		}
		return nil
	}
	m[role+"_packed"] = n
	peerStateInto(m, p, n)
	return nil
}

// peerStateInto states why the peer packed as n has no address, under the prefix p (ruling T7d, T8e): <p>_state max
// or non-canonical, or for a canonical peer of a namespace with no address form <p>_namespace_label from facts.tsv,
// else <p>_state unknown-namespace (T5p).
func peerStateInto(m map[string]any, p string, n int64) {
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
// forward flags, each only when its bit was set; a peer without an address keeps its packed id (peerInto). The error
// is a refused budget of a peer's t2 join (plan 4I6c ruling T11b).
func forwardRaw(raw map[string]any, f *postbox.Forward, j joins) error {
	out := map[string]any{}
	if f.Author != 0 {
		if err := peerInto(out, "author", "author_peer", f.Author, j); err != nil {
			return err
		}
	}
	out["date"] = int64(f.Date)
	out["date_unit"] = unitForwardDate
	if f.Flags&2 != 0 {
		if err := peerInto(out, "source", "source_peer", f.SourcePeer, j); err != nil {
			return err
		}
	}
	if f.Flags&4 != 0 {
		sm := map[string]any{"namespace": int64(f.SourceMessage.Namespace), "id": int64(f.SourceMessage.ID)}
		if err := peerInto(sm, "peer", "peer", f.SourceMessage.Peer, j); err != nil {
			return err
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
	return nil
}
