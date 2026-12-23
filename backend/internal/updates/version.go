// Package updates is what the API knows of new versions (DEC-204): it asks once a day which versions were published, keeps the answer,
// and, when the owner says so, leaves a request for the updater, the only service that can replace the containers. The two talk through
// files in a volume of their own (exchange.go), because the database is one of the things an update may have to put back.
package updates

import (
	"regexp"
	"strconv"
)

// Version is a published version: MAJOR.MINOR.PATCH. Z only fixes, Y brings something new, X asks for the attention of who runs it.
type Version struct{ Major, Minor, Patch int }

var versionRe = regexp.MustCompile(`^(0|[1-9]\d{0,5})\.(0|[1-9]\d{0,5})\.(0|[1-9]\d{0,5})$`)

// Parse reads "1.2.3". A commit or "dev", which is what a copy built from the source calls itself, is not a version.
func Parse(s string) (Version, bool) {
	m := versionRe.FindStringSubmatch(s)
	if m == nil {
		return Version{}, false
	}
	var v Version
	v.Major, _ = strconv.Atoi(m[1])
	v.Minor, _ = strconv.Atoi(m[2])
	v.Patch, _ = strconv.Atoi(m[3])
	return v, true
}

func (v Version) String() string {
	return strconv.Itoa(v.Major) + "." + strconv.Itoa(v.Minor) + "." + strconv.Itoa(v.Patch)
}

// Newer says whether v comes after o.
func (v Version) Newer(o Version) bool {
	if v.Major != o.Major {
		return v.Major > o.Major
	}
	if v.Minor != o.Minor {
		return v.Minor > o.Minor
	}
	return v.Patch > o.Patch
}
