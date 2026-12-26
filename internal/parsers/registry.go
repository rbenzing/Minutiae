// Package parsers is the reviewable list of compiled-in parsers and the rules a
// registry must satisfy. There is no init-time self-registration: All is a literal
// list, so adding a parser is a visible change to this package.
package parsers

import (
	"github.com/rbenzing/minutiae/internal/parse"
	"github.com/rbenzing/minutiae/internal/parsers/androidcalendar"
	"github.com/rbenzing/minutiae/internal/parsers/androidcalllog"
	"github.com/rbenzing/minutiae/internal/parsers/androidcontacts"
	"github.com/rbenzing/minutiae/internal/parsers/androidgallery"
	"github.com/rbenzing/minutiae/internal/parsers/androidgooglemessages"
	"github.com/rbenzing/minutiae/internal/parsers/androidmms"
	"github.com/rbenzing/minutiae/internal/parsers/androidsignal"
	"github.com/rbenzing/minutiae/internal/parsers/androidtelegram"
	"github.com/rbenzing/minutiae/internal/parsers/androidwacontacts"
	"github.com/rbenzing/minutiae/internal/parsers/androidwhatsapp"
	"github.com/rbenzing/minutiae/internal/parsers/chromium"
	"github.com/rbenzing/minutiae/internal/parsers/instagram"
	"github.com/rbenzing/minutiae/internal/parsers/iosaddressbook"
	"github.com/rbenzing/minutiae/internal/parsers/ioscalendar"
	"github.com/rbenzing/minutiae/internal/parsers/ioscalls"
	"github.com/rbenzing/minutiae/internal/parsers/iosphotos"
	"github.com/rbenzing/minutiae/internal/parsers/iossignal"
	"github.com/rbenzing/minutiae/internal/parsers/iossms"
	"github.com/rbenzing/minutiae/internal/parsers/iostelegram"
	"github.com/rbenzing/minutiae/internal/parsers/ioswacalls"
	"github.com/rbenzing/minutiae/internal/parsers/ioswacontacts"
	"github.com/rbenzing/minutiae/internal/parsers/ioswhatsapp"
	"github.com/rbenzing/minutiae/internal/parsers/mediafiles"
	"github.com/rbenzing/minutiae/internal/parsers/messenger"
	"github.com/rbenzing/minutiae/internal/parsers/safari"
	"github.com/rbenzing/minutiae/internal/parsers/snapchat"
)

// claimsEnabled allows table claims in Meta (plan 4G). A claiming parser also needs a
// generated recovery hash (the "<name>.recover" identity).
const claimsEnabled = true

// All returns every compiled-in parser in a fixed order: 4D adds the Android telephony
// parsers, 4E and 4F append to it.
func All() []parse.Parser {
	return []parse.Parser{
		androidmms.Parser{},
		androidcalllog.Parser{},
		androidcontacts.Parser{},
		iossms.Parser{},
		ioscalls.Parser{},
		iosaddressbook.Parser{},
		chromium.Parser{},
		safari.Parser{},
		androidwhatsapp.Parser{},
		androidwacontacts.Parser{},
		ioswhatsapp.Parser{},
		ioswacalls.Parser{},
		ioswacontacts.Parser{},
		androidcalendar.Parser{},
		ioscalendar.Parser{},
		androidtelegram.Parser{},
		androidgooglemessages.Parser{},
		iostelegram.Parser{},
		androidgallery.Parser{},
		iosphotos.Parser{},
		mediafiles.Parser{},
		androidsignal.Parser{},
		iossignal.Parser{},
		instagram.Android{},
		instagram.IOS{},
		snapchat.Messages{},
		snapchat.Android{},
		snapchat.IOS{},
		messenger.Messages{},
		messenger.Android{},
	}
}
