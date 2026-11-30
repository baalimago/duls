package agent

import "github.com/baalimago/duls/internal/activity"

// Activity is what is hot in the tree, bounded like the rest of the document:
// the source that ranked, what became of the version-control log, the commits
// it kept and skipped, the top files and anchors with how many more
// (architecture/activity.md).
type Activity struct {
	Source      string       `json:"source"`
	Git         string       `json:"git"`
	Commits     *int         `json:"commits"`
	SkippedBots *int         `json:"skippedBots"`
	SkippedMass *int         `json:"skippedMass"`
	Files       []ActiveFile `json:"files"`
	FilesMore   int          `json:"filesMore"`
	Anchors     []string     `json:"anchors"`
	AnchorsMore int          `json:"anchorsMore"`
}

// ActiveFile is one ranked file and the test files that travel with it.
// Churn and Commits cover the file and its tests and are null unless the log
// ranked; Churn alone is null when a binary change left the lines unproven.
// Tests counts a Go source file's test files and is null for any other file,
// where pairing does not apply.
type ActiveFile struct {
	Path    string `json:"path"`
	Bytes   int64  `json:"bytes"`
	Churn   *int64 `json:"churn"`
	Commits *int   `json:"commits"`
	Tests   *int   `json:"tests"`
}

// active states the ranking; the commit counts are null unless the log was
// read whole.
func active(r *activity.Result) *Activity {
	if r == nil {
		return nil
	}
	out := &Activity{
		Source: r.Source.String(), Git: r.Git.String(),
		Files: make([]ActiveFile, 0, len(r.Top)), FilesMore: r.TopMore,
		Anchors: append([]string{}, r.Anchors...), AnchorsMore: r.AnchorsMore,
	}
	if r.Git == activity.GitOK {
		commits, bots, mass := r.Commits, r.SkippedBots, r.SkippedMass
		out.Commits, out.SkippedBots, out.SkippedMass = &commits, &bots, &mass
	}
	for _, f := range r.Top {
		file := ActiveFile{Path: f.Path, Bytes: f.Bytes}
		if f.Tests >= 0 {
			tests := f.Tests
			file.Tests = &tests
		}
		if f.Churn >= 0 {
			churn := f.Churn
			file.Churn = &churn
		}
		if f.Commits >= 0 {
			commits := f.Commits
			file.Commits = &commits
		}
		out.Files = append(out.Files, file)
	}
	return out
}
