package plan

import (
	"fmt"
	"regexp"
	"strconv"

	"github.com/alekzonder/onebuilder/pkg/module"
)

// A version is a positive number without leading zeros, small enough to
// add to.
var versionRE = regexp.MustCompile(`^[1-9][0-9]{0,17}$`)

// ValidVersion reports whether a tag is a version onebuilder can increment.
func ValidVersion(version string) bool { return versionRE.MatchString(version) }

func number(version string) (int64, bool) {
	if !ValidVersion(version) {
		return 0, false
	}
	n, err := strconv.ParseInt(version, 10, 64)
	return n, err == nil
}

// NextVersion is the version after the current one: one more, or "1" when
// there is no current version or it is not a number.
func NextVersion(current string) string {
	n, ok := number(current)
	if !ok {
		return "1"
	}
	return strconv.FormatInt(n+1, 10)
}

// After is the version to try after one that turned out to be taken.
func After(version string) string { return NextVersion(version) }

// Prefer picks the version to try after a conflict on tried: the module's
// hint when it is a number beyond tried, otherwise the next one.
func Prefer(tried, hint string) string {
	t, okT := number(tried)
	h, okH := number(hint)
	if okT && okH && h > t {
		return hint
	}
	return After(tried)
}

func short(rev string) string {
	if len(rev) > 7 {
		return rev[:7]
	}
	return rev
}

// modifiedNote tells that a skipped build stands on an artifact built from a
// tree with uncommitted changes.
func modifiedNote(art *module.Artifact) string {
	if art.Modified {
		return " (modified tree)"
	}
	return ""
}

// Decision says whether to build and why, in words for a person.
type Decision struct {
	Build  bool
	Reason string
}

// Decide compares the published artifact with the commit rev.
//
// hasCommit reports whether the clone has a commit; changed lists the paths
// that differ between a commit and rev. An error of changed is returned: a
// diff that failed must not pass for "nothing changed". A change of the
// path always, when it is not empty, counts whatever watch and ignore say.
func Decide(art *module.Artifact, rev string, hasCommit func(string) bool, changed func(from string) ([]string, error), watch, ignore []string, always string) (Decision, error) {
	switch {
	case art == nil:
		return Decision{Build: true, Reason: "no artifact yet"}, nil
	case art.Revision == "":
		return Decision{Build: true, Reason: "the artifact has no revision"}, nil
	case art.Revision == rev:
		return Decision{Reason: "already built from " + short(rev) + modifiedNote(art)}, nil
	case !hasCommit(art.Revision):
		return Decision{Build: true, Reason: fmt.Sprintf("revision %s of the artifact is not in the repository", short(art.Revision))}, nil
	}
	files, err := changed(art.Revision)
	if err != nil {
		return Decision{}, err
	}
	var first string
	count := 0
	for _, f := range files {
		if (always == "" || f != always) && !Match(watch, ignore, f) {
			continue
		}
		if count == 0 {
			first = f
		}
		count++
	}
	switch count {
	case 0:
		return Decision{Reason: "no changes in watched paths" + modifiedNote(art)}, nil
	case 1:
		return Decision{Build: true, Reason: "changed: " + first}, nil
	}
	return Decision{Build: true, Reason: fmt.Sprintf("changed: %s and %d more", first, count-1)}, nil
}
