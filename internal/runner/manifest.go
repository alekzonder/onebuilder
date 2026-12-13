package runner

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"

	"github.com/alekzonder/onebuilder/internal/plan"
)

type releaseImage struct {
	Ref     string `json:"ref"`
	Version string `json:"version"`
	Digest  string `json:"digest"`
}

type releaseManifest struct {
	Revision string         `json:"revision"`
	Images   []releaseImage `json:"images"`
}

var validDigest = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

func (j *job) collect() {
	x := j.x
	if x.incomplete != "" || j.res.Status == StatusWould {
		return
	}
	a := j.art
	ref := j.b.ReleaseImage
	switch {
	case j.res.Status != StatusSkipped && j.res.Status != StatusBuilt:
		x.incomplete = fmt.Sprintf("build %q was %s", j.b.Name, j.res.Status)
	case a == nil || a.Modified || !plan.ValidVersion(a.Version) || a.Version != j.res.Version || a.Ref != ref+":"+a.Version || !validDigest.MatchString(a.Digest):
		x.incomplete = fmt.Sprintf("build %q has no verified version", j.b.Name)
	default:
		image := releaseImage{ref, a.Version, a.Digest}
		if prev, ok := x.images[ref]; ok && prev != image {
			x.incomplete = fmt.Sprintf("build %q conflicts with another version of the same image", j.b.Name)
			return
		}
		x.images[ref] = image
	}
}

// Compare with the revision of the previous image. A new commit alone
// must not change the release when the watched files are unchanged.
func (j *job) manifestChanged() bool {
	m := releaseManifest{Revision: j.x.rev, Images: make([]releaseImage, 0, len(j.x.images))}
	for _, im := range j.x.images {
		m.Images = append(m.Images, im)
	}
	sort.Slice(m.Images, func(i, k int) bool { return m.Images[i].Ref < m.Images[k].Ref })
	data, _ := json.Marshal(m)
	j.manifest = string(data)
	if j.art == nil || j.art.Modified {
		return true
	}
	m.Revision = j.art.Revision
	previous, _ := json.Marshal(m)
	return string(previous) != j.art.ReleaseManifest
}
