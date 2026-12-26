package instagram

import (
	"strings"

	"github.com/rbenzing/minutiae/internal/decode/chat"
	"github.com/rbenzing/minutiae/internal/decode/plist/keyed"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowcell"
	"github.com/rbenzing/minutiae/internal/decode/sqlitedb/rowrun"
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/records"
	"github.com/rbenzing/minutiae/internal/recordtypes/call"
	"github.com/rbenzing/minutiae/internal/recordtypes/common"
)

func iosMessageSpecs() []parse.ColumnSpec {
	return []parse.ColumnSpec{
		rowcell.Column("message_id", "text", true), rowcell.Column("thread_id", "text", true), rowcell.Column("archive", "blob", true),
	}
}

func iosThreadSpecs() []parse.ColumnSpec {
	return []parse.ColumnSpec{
		rowcell.Column("thread_id", "text", true), rowcell.Column("viewer_id", "text", true), rowcell.Column("metadata", "blob", true),
	}
}

// fileOwner is the account id the app names its database after, "" for another name.
func fileOwner(in *parse.Input) string {
	base := in.Primary.Logical[strings.LastIndexByte(in.Primary.Logical, '/')+1:]
	name, ok := strings.CutSuffix(base, ".db")
	if !ok || !chat.Digits(name) {
		return ""
	}
	return name
}

// iosPerson reads a user; without an id it names nobody.
func iosPerson(a *keyed.Archive, v any) (p chat.Person) {
	o, ok := a.Object(v, "IGUser")
	if !ok {
		return p
	}
	p = chat.Person{ID: a.Text(o.F["pk"]), Username: a.Text(o.F["userName"]), Name: a.Text(o.F["fullName"])}
	putInterop(&p, a.Text(o.F["interop_messaging_user_fbid"]))
	return p.Clean()
}

// must is the value of a key that every archive of these versions has: without it a part is missing, not empty.
func must(a *keyed.Archive, o keyed.Object, key string) any {
	v := o.F[key]
	a.Damaged = a.Damaged || a.Get(v) == nil
	return v
}

// truth is a truth value, nil when the archive has none.
func truth(a *keyed.Archive, v any) *bool {
	n, ok := a.Num(v)
	if !ok {
		return nil
	}
	b := n != 0
	return &b
}

func iosThreadCells(m parse.MapContext, row parse.Row, prefix string) rowcell.Cells {
	return rowcell.Cells{Row: row, Cols: rowrun.Resolve(m, tblThreads, rowcell.Names(iosThreadSpecs())...), Raw: map[string]any{}, Unknown: map[string]any{}, Prefix: prefix}
}

// iosConversation reads the metadata of a thread row.
func iosConversation(m parse.MapContext, c rowcell.Cells) conversation {
	cv := conversation{Owner: string(c.Bytes("viewer_id")), Thread: chat.Thread{ID: string(c.Bytes("thread_id"))}, Unknown: c.Unknown}
	if cv.Owner == "" {
		cv.Owner = fileOwner(m.Input())
	}
	var n named
	listed := false
	cv.State = keyed.Read(c.Blob("metadata"), m.Input().Budget, func(a *keyed.Archive, root any) bool {
		o, ok := root.(keyed.Object)
		if !ok || o.Class != "IGDirectThreadMetadata" {
			return false
		}
		cv.Thread.Title = a.Text(o.F["NSString*threadTitle"])
		cv.Thread.Group = truth(a, must(a, o, "BOOLisGroup"))
		var users []any
		users, listed = a.List(must(a, o, "NSArray<IGUser *>*users"))
		for _, v := range users {
			p := iosPerson(a, v)
			n.members.Add(p)
			n.all.Add(p)
		}
		if v := o.F["NSArray<IGUser *>*leftUsers"]; a.Get(v) != nil {
			for _, e := range a.Items(v) {
				n.all.Add(iosPerson(a, e))
			}
		}
		if v := o.F["IGUser*inviter"]; a.Get(v) != nil {
			n.all.Add(iosPerson(a, v))
		}
		return true
	})
	n.finish(&cv, listed, true)
	return cv
}

func (e *memo) iosThread(m parse.MapContext, id string) (conversation, error) {
	if cv, ok := e.Get(m.Input(), id); ok {
		return cv, nil
	}
	cv := conversation{Owner: fileOwner(m.Input()), Thread: chat.Thread{ID: id}}
	rows, st, err := rowcell.MatchText(m, tblThreads, "thread_id", []byte(id))
	if err != nil {
		return cv, err
	}
	switch {
	case st == rowcell.Undecided || len(rows) > 1:
		cv.Undecided = true
	case len(rows) == 0:
		cv.NoRow = true
	default:
		cv = iosConversation(m, iosThreadCells(m, rows[0], tblThreads+"."))
	}
	return e.keep(id, cv), nil
}

func iosMessages(e *memo) parse.TableMapping {
	return parse.TableMapping{Table: tblMessages, Columns: iosMessageSpecs(), Map: func(m parse.MapContext, row parse.Row) ([]records.Record, error) {
		base, err := chat.NewBase(app, m, row)
		if err != nil {
			return nil, err
		}
		raw := base.Raw
		c := rowcell.Cells{Row: row, Cols: rowrun.Resolve(m, tblMessages, rowcell.Names(iosMessageSpecs())...), Raw: raw, Unknown: base.Unknown}
		it := item{}
		state := keyed.Read(c.Blob("archive"), m.Input().Budget, func(a *keyed.Archive, root any) bool {
			o, ok := root.(keyed.Object)
			if !ok || o.Class != "IGDirectPublishedMessage" {
				return false
			}
			it = iosItem(a, o, &base)
			return true
		})
		rowcell.PutText(raw, chat.RawState, state)
		id := string(c.Bytes("thread_id"))
		cv := conversation{Owner: fileOwner(m.Input()), Thread: chat.Thread{ID: id}}
		switch {
		case lost(base.Unknown, "thread_id"):
			cv.Undecided = true
		case id == "":
			cv.NoRow = true
		default:
			if cv, err = e.iosThread(m, id); err != nil {
				return nil, err
			}
		}
		cv.state(base)
		base.Owner = cv.Owner
		return []records.Record{it.build(base, string(c.Bytes("message_id")), cv.Thread)}, nil
	}}
}

// iosItem reads the archive of a message.
func iosItem(a *keyed.Archive, o keyed.Object, base *chat.Base) item {
	raw, it := base.Raw, item{}
	if md, ok := a.Object(must(a, o, "IGDirectPublishedMessageMetadata*metadata"), "IGDirectPublishedMessageMetadata"); ok {
		it.Sender = a.Text(must(a, md, "NSString*senderPk"))
		rowcell.PutText(raw, "client_item_id", cleanID(a.Text(md.F["NSString*clientContext"])))
		if sec, ok := a.Date(must(a, md, "NSDate*serverTimestamp")); ok {
			if base.Time, ok = cocoa(sec); !ok {
				raw["timestamp_status"] = "invalid"
			}
		}
	}
	if a.Flag(o.F["BOOLisShhMode"]) {
		raw["vanish_mode"] = true
	}
	if a.Text(o.F["NSString*encryptedPayload"]) != "" {
		raw["encrypted_payload_state"] = stateNotRead
	}
	iosContent(a, must(a, o, "IGDirectPublishedMessageContent*content"), &it, raw)
	if v := o.F["NSArray<IGDirectMessageReaction *>*reactions"]; a.Get(v) != nil {
		for _, e := range a.Items(v) {
			it.Reacted++
			if r, ok := a.Object(e, "IGDirectMessageReaction"); ok && len(it.Reactions) < rowcell.MaxList {
				x := reaction{User: a.Text(r.F["USER_BASED_REACTION_USER_ID"]), Emoji: a.Text(r.F["USER_BASED_REACTION_EMOJI_UNICODE"])}
				if sec, ok := a.Date(r.F["USER_BASED_REACTION_SERVER_TIMESTAMP"]); ok {
					at, ok := cocoa(sec)
					if x.Invalid = !ok; ok {
						x.At = at
					}
				}
				it.Reactions = append(it.Reactions, x)
			}
		}
	}
	if v := o.F["IGDirectEmbeddedPublishedMessage*quotedMessage"]; a.Get(v) != nil {
		if q, ok := a.Object(v, "IGDirectEmbeddedPublishedMessage"); ok {
			it.Quote = &quote{}
			if md, ok := a.Object(q.F["IGDirectPublishedMessageMetadata*metadata"], "IGDirectPublishedMessageMetadata"); ok {
				it.Quote.ID, it.Quote.Sender = a.Text(md.F["NSString*serverId"]), a.Text(md.F["NSString*senderPk"])
			}
			if ct, ok := a.Object(q.F["IGDirectPublishedMessageContent*content"], "IGDirectPublishedMessageContent"); ok {
				it.Quote.Text = a.Text(ct.F["NSString*string"])
			}
		}
	}
	return it
}

func iosContent(a *keyed.Archive, v any, it *item, raw map[string]any) {
	ct, ok := a.Object(v, "IGDirectPublishedMessageContent")
	if !ok {
		return
	}
	if n, ok := a.Num(ct.F["NSUIntegereditCount"]); ok && n > 0 {
		raw["edit_count"] = n
	}
	it.Type = a.Text(ct.F["codedSubtype"])
	switch it.Type {
	case "SUBTYPE_TEXT":
		it.Type, it.Text = typeText, a.Text(ct.F["NSString*string"])
		return
	case "SUBTYPE_MEDIA":
		if md := iosMedia(a, ct.F["IGDirectPublishedMessageMedia*media"]); md != nil {
			it.Type, it.Media = typeMedia, md
			return
		}
	case "SUBTYPE_THREAD_ACTIVITY":
		act, ok := a.Object(ct.F["IGDirectThreadActivityAnnouncement*threadActivity"], "IGDirectThreadActivityAnnouncement")
		if !ok {
			break
		}
		if a.Flag(act.F["BOOLhiddenInThread"]) {
			raw["hidden_in_thread"] = true
		}
		switch sub := a.Text(act.F["codedSubtype"]); sub {
		case "SUBTYPE_ACTION":
			it.Type, it.Text = typeAction, a.Text(act.F["NSString*actionLogTitle"])
			return
		case "SUBTYPE_VOIP":
			it.Type = typeCall
			if it.Call = iosCall(a, act, raw); it.Call != nil {
				return
			}
		default:
			raw["activity_type"] = common.CleanText([]byte(sub), rowcell.MaxText).Text
		}
	}
	it.ContentOff = true
}

// iosCall reads an event of a call. Numbers other than 1 (started) and 4 (ended) were not seen.
func iosCall(a *keyed.Archive, act keyed.Object, raw map[string]any) *event {
	ev := &event{ID: a.Text(act.F["NSString*videoCallId"]), Description: a.Text(act.F["NSString*voipTitle"])}
	n, ok := a.Num(act.F["IGDirectVideoCallEventTypevoipEventType"])
	if ok {
		raw["voip_event_type"] = n
	}
	ev.DidJoin, ev.AudioOnly, ev.Kind = truth(a, must(a, act, "BOOLdidJoin")), truth(a, must(a, act, "BOOLthreadHasAudioOnlyCall")), call.KindUnknown
	if ev.AudioOnly != nil {
		ev.Kind = call.KindVideo
		if *ev.AudioOnly {
			ev.Kind = call.KindVoice
		}
	}
	switch {
	case ok && n == 1:
		ev.Event = chat.EventStart
	case ok && n == 4:
		ev.Event = chat.EventEnd
	default:
		rowcell.PutText(raw, "call_id", cleanID(ev.ID))
		return nil
	}
	return ev
}

// iosMedia reads a photo; another kind of media is nil: none was seen.
func iosMedia(a *keyed.Archive, v any) *media {
	o, ok := a.Object(v, "IGDirectPublishedMessageMedia")
	if !ok || a.Text(o.F["codedSubtype"]) != "SUBTYPE_PERMANENT_MEDIA" {
		return nil
	}
	pm, ok := a.Object(o.F["IGDirectPublishedMessagePermanentMedia*permanentMedia"], "IGDirectPublishedMessagePermanentMedia")
	if !ok || a.Text(pm.F["codedSubtype"]) != "SUBTYPE_PHOTO" {
		return nil
	}
	ph, ok := a.Object(pm.F["IGPhoto*photo"], "IGPhoto")
	if !ok {
		return nil
	}
	md := &media{Kind: "photo", ID: a.Text(ph.F["kIGPhotoMediaID"])}
	best := int64(-1)
	for _, e := range a.Items(ph.F["imageVersions"]) {
		iv, ok := a.Object(e, "IGImageURL")
		if !ok {
			continue
		}
		w, h := length(a, iv.F["width"]), length(a, iv.F["height"])
		if area := area(w, h); area > best {
			if u, ok := a.Object(iv.F["url"], "NSURL"); ok {
				best, md.URL = area, a.Text(u.F["NS.relative"])
			}
		}
	}
	return md
}

// length is a size the archive holds as a real number.
func length(a *keyed.Archive, v any) int64 {
	switch x := a.Get(v).(type) {
	case float64:
		if x >= 1 && x <= 1<<20 {
			return int64(x)
		}
	case int64:
		return x
	}
	return 0
}

func iosThreads() parse.TableMapping {
	return parse.TableMapping{Table: tblThreads, Columns: iosThreadSpecs(), Map: func(m parse.MapContext, row parse.Row) ([]records.Record, error) {
		return iosConversation(m, iosThreadCells(m, row, "")).contacts(m, row)
	}}
}
