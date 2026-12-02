// Package plan decides whether a build has something to do and which
// version comes next. It reads nothing itself: the caller hands it the
// artifact, the commits and the diff.
package plan

import (
	"fmt"
	"path"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
)

// isGlob reports whether a pattern has characters with a special meaning.
func isGlob(pattern string) bool {
	return strings.ContainsAny(pattern, "*?[{\\")
}

// Validate checks patterns of "watch" and "ignore": paths relative to the
// root of the repository.
func Validate(patterns []string) error {
	for _, p := range patterns {
		clean := path.Clean(p)
		switch {
		case p == "":
			return fmt.Errorf("invalid pattern %q: it is empty", p)
		case strings.HasPrefix(p, "/"), clean == "..", strings.HasPrefix(clean, "../"):
			return fmt.Errorf("invalid pattern %q: use a path relative to the root of the repository", p)
		case !doublestar.ValidatePattern(strings.TrimSuffix(p, "/")):
			return fmt.Errorf("invalid pattern %q", p)
		}
	}
	return nil
}

// normalize brings a pattern to the form paths of a diff have: no "./", no
// "//", no "." segments. The root itself, "." or "./", is everything.
func normalize(pattern string) string {
	if isGlob(pattern) {
		for strings.HasPrefix(pattern, "./") {
			pattern = strings.TrimPrefix(pattern, "./")
		}
		return pattern
	}
	clean := path.Clean(pattern)
	switch {
	case clean == ".":
		return "**"
	case strings.HasSuffix(pattern, "/"):
		return clean + "/"
	}
	return clean
}

// matchOne reports whether one pattern covers the path.
//
// A pattern ending in "/" covers everything below that directory. A pattern
// without glob characters covers that path and everything below it. Any
// other pattern is a glob over the whole path, where "*" stays within one
// path segment and "**" crosses segments.
func matchOne(pattern, file string) bool {
	pattern = normalize(pattern)
	if strings.HasSuffix(pattern, "/") && !isGlob(pattern) {
		return strings.HasPrefix(file, pattern)
	}
	if !isGlob(pattern) {
		return file == pattern || strings.HasPrefix(file, pattern+"/")
	}
	if strings.HasSuffix(pattern, "/") {
		pattern += "**"
	}
	ok, err := doublestar.Match(pattern, file)
	return err == nil && ok
}

func matchAny(patterns []string, file string) bool {
	for _, p := range patterns {
		if matchOne(p, file) {
			return true
		}
	}
	return false
}

// Match reports whether a changed path matters to a build: it is covered by
// watch and not by ignore. Without watch every path is covered.
func Match(watch, ignore []string, file string) bool {
	return (len(watch) == 0 || matchAny(watch, file)) && !matchAny(ignore, file)
}
