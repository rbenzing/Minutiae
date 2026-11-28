package iostelegram

import (
	"strconv"

	"github.com/rbenzing/minutiae/internal/decode/postbox"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/recordtypes/common"
)

// The Postbox classes of a t2 root the peer join names (design 4.6, 10.2), and peerInfo.Class of each.
const (
	classUser      = "TelegramUser"
	classGroup     = "TelegramGroup"
	classChannel   = "TelegramChannel"
	classCommunity = "TelegramCommunity"
	classSecret    = "TelegramSecretChat"
)

// The join states of a peer (plan "State vocabularies"): raw.thread_title_state and raw.counterparty_state use
// no-peer-row, blob-undecided and not-joined-recovered; raw.peer_class_state (and <p>_class_state of a named peer) uses
// no-peer-row, not-joined-recovered and the class words below (ruling T8d).
const (
	joinNoPeerRow     = "no-peer-row"
	joinBlobUndecided = "blob-undecided"
	joinNotJoined     = "not-joined-recovered"
)

// The class states of a peer whose class the t2 row cannot give (ruling T8d): a hash the type table does not name
// (unknown, ambiguous, or of a nested or generic rendering), a decoded row of a class that does not fit the peer's
// namespace (a sealed root is a known class that fits none), or a row that is not read whole.
const (
	classUnknown   = "unknown-class"
	classMismatch  = "class-mismatch"
	classUndecided = "undecided"
)

// peerInfo is what the t2 row of one peer gives the message mapping (design 10.2, rulings T5v2, T8d): Class is the
// Postbox class of the row's root when the type table names one of the five peer classes (user, group, channel,
// community, secret), else "" with ClassState unknown-class or class-mismatch (another named or a sealed class); Title the cleaned `t` of a group or channel peer (TitleState undecided when the key is there but gives
// no title: a conflict, another wire type, an empty text; TitleAltered when the cleaning changed it); Counterparty the
// `r` of a TelegramSecretChat row (HasCounterparty false when it gives none); State "" for a row read whole, else
// no-peer-row, blob-undecided (a value that is not a BLOB, a read that stopped or a Get that failed: every field is
// undecided, ruling T5s) or not-joined-recovered (the typed pass).
type peerInfo struct {
	Class           string
	ClassState      string
	Title           string
	TitleState      string
	TitleAltered    bool
	Counterparty    int64
	HasCounterparty bool
	State           string
}

// peerCache holds the peerInfo of every peer the run asked t2 for (one Get per distinct peer, hit or miss); each entry
// charges 256 bytes plus its title to the job budget, freed by release after the run.
type peerCache struct {
	m       map[int64]peerInfo
	b       postbox.Budget
	charged int64
	gets    *int64 // the run's peerGets counter
}

// newPeerCache is an empty cache charging b and counting its Gets in gets.
func newPeerCache(b postbox.Budget, gets *int64) *peerCache {
	return &peerCache{m: map[int64]peerInfo{}, b: b, gets: gets}
}

// peerEntryCost is the budget an entry charges besides its title.
const peerEntryCost = 256

// release frees what the entries charged.
func (c *peerCache) release() {
	if c == nil {
		return
	}
	if c.b != nil && c.charged > 0 {
		c.b.Free(c.charged)
	}
	c.charged, c.m = 0, nil
}

// get is the peerInfo of the peer packed as packed: from the cache, else from one m.Get of t2 (counted). An entry the
// budget cannot hold is returned uncached.
func (c *peerCache) get(m parse.MapContext, tab typeTable, packed int64) peerInfo {
	if info, ok := c.m[packed]; ok {
		return info
	}
	*c.gets++
	info := readPeer(m, tab, packed)
	cost := int64(peerEntryCost + len(info.Title))
	if c.b == nil || c.b.Alloc(cost) != nil {
		return info
	}
	c.charged += cost
	c.m[packed] = info
	return info
}

// readPeer reads the t2 row of packed (design 4.6, 10.2): the class of its root through the type table only, then
// the title of a namespace 1 or 2 peer (`t`) or the counterparty of a namespace 3 peer (`r`, of a TelegramSecretChat
// row only), each through the find-by-key view. A value read in part is blob-undecided whole (ruling T5s).
func readPeer(m parse.MapContext, tab typeTable, packed int64) peerInfo {
	row, found, err := m.Get(tablePeers, packed)
	switch {
	case err != nil:
		return peerInfo{State: joinBlobUndecided}
	case !found:
		return peerInfo{State: joinNoPeerRow}
	}
	b, st := blobCell(row, m.Column(tablePeers, "value"))
	if st != "" {
		return peerInfo{State: joinBlobUndecided}
	}
	bud := budgetOf(m)
	val, root, err := postbox.ReadRoot(b, postboxOpts(bud))
	defer val.Release()
	if err != nil {
		return peerInfo{State: joinBlobUndecided}
	}
	info := peerInfo{}
	info.Class, info.ClassState = peerClassOf(tab.classOf(root.Hash))
	switch postbox.SplitPeerID(packed).Namespace {
	case 1, 2:
		f, fst, ok := lookup(root, "t", postbox.TString)
		switch {
		case ok:
			cl := common.CleanText(f.Bytes, maxName)
			info.Title, info.TitleAltered = cl.Text, len(cl.Flags) > 0
			if cl.Text == "" {
				info.TitleState = fieldUndecided
			}
		case fst != "":
			info.TitleState = fieldUndecided
		}
	case 3:
		if info.Class == "secret" {
			if f, _, ok := lookup(root, "r", postbox.TInt64); ok {
				info.Counterparty, info.HasCounterparty = f.Int, true
			}
		}
	}
	return info
}

// peerClassOf is peerInfo.Class and ClassState of a root class as the type table answers it (ruling T8d): one of the
// five peer classes, else class-mismatch (another named class, or a sealed one), else unknown-class.
func peerClassOf(name, state string) (class, classState string) {
	switch {
	case state == itemSealed:
		return "", classMismatch
	case state != "":
		return "", classUnknown
	}
	switch name {
	case classUser:
		return "user", ""
	case classGroup:
		return "group", ""
	case classChannel:
		return "channel", ""
	case classCommunity:
		return "community", ""
	case classSecret:
		return "secret", ""
	}
	return "", classMismatch
}

// classFor is the peer class of p as its t2 row's structure gives it, or the class state (ruling T8d): the row's class
// only when it fits the namespace (user 0, group 1, channel or community 2, secret 3); else no-peer-row,
// not-joined-recovered, undecided (a row not read whole, a Get that failed), unknown-class or class-mismatch.
func classFor(p postbox.PeerID, info peerInfo) (class, state string) {
	switch info.State {
	case "":
	case joinBlobUndecided:
		return "", classUndecided
	default:
		return "", info.State
	}
	if info.Class == "" {
		return "", info.ClassState
	}
	var ns int32
	switch info.Class {
	case "user":
		ns = 0
	case "group":
		ns = 1
	case "channel", "community":
		ns = 2
	default: // secret
		ns = 3
	}
	if ns != p.Namespace {
		return "", classMismatch
	}
	return info.Class, ""
}

// address is the address of a peer (design 10.2, the 4I4 T4 forms), with the unpacked id in decimal, never offset:
// user:<id> (namespace 0), chat:<id> (1), channel:<id> (2), or community:<id> for a namespace-2 peer whose decoded row
// is a TelegramCommunity; state is the class state of a namespace-2 peer whose row gives no class (classFor: the
// address is then the namespace's form channel:, rulings Q7, T8d), or max or non-canonical with no address. A secret
// chat (3) is addressed by its counterparty (participantsOf); every other namespace has no address and no state here.
func address(p postbox.PeerID, info peerInfo) (addr, state string) {
	switch {
	case p.Max:
		return "", peerMax
	case !p.Canonical:
		return "", peerNonCanon
	}
	id := strconv.FormatInt(p.ID, 10)
	switch p.Namespace {
	case 0:
		return "user:" + id, ""
	case 1:
		return "chat:" + id, ""
	case 2:
		cls, st := classFor(p, info)
		if cls == "community" {
			return "community:" + id, ""
		}
		return "channel:" + id, st
	}
	return "", ""
}

// joins are the peer joins of one mapping call: the context, the type table and the env (nil in the typed pass,
// where nothing is joined).
type joins struct {
	m   parse.MapContext
	tab typeTable
	e   *env
}

// info is the peerInfo of packed: not-joined-recovered in the typed pass, else the cache's.
func (j joins) info(packed int64) peerInfo {
	if j.e == nil || j.e.peers == nil {
		return peerInfo{State: joinNotJoined}
	}
	return j.e.peers.get(j.m, j.tab, packed)
}

// addr is the address of a packed peer named in an entry or an attribute and its join state: only a namespace-2 peer
// asks t2 (its class names channel or community).
func (j joins) addr(packed int64) (string, string) {
	p := postbox.SplitPeerID(packed)
	var info peerInfo
	if !p.Max && p.Canonical && p.Namespace == 2 {
		info = j.info(packed)
	}
	return address(p, info)
}
