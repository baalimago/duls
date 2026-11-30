package agent_test

import (
	"strings"
	"testing"
	"time"

	"github.com/baalimago/duls/internal/activity"
	"github.com/baalimago/duls/internal/agent"
	"github.com/baalimago/duls/internal/inspect"
	"github.com/baalimago/duls/internal/plan"
	"github.com/baalimago/duls/internal/role"
	"github.com/baalimago/duls/internal/scan"
)

func TestEncodeWritesTheAlgorithmFacts(t *testing.T) {
	t.Parallel()
	got, err := agent.Encode(agent.Request{Root: "/root", View: plan.View{
		Totals: plan.Totals{
			Files: 6, Bytes: 420, Lines: 84, BytesExact: true, LinesExact: true,
			Measured: 6,
			Types:    []plan.TypeShare{{Ext: ".md", Files: 6, Share: 100}},
			Roles:    []plan.RoleShare{{Role: role.Docs, Files: 6, Lines: 84, Share: 100}},
		},
		Entries: []plan.Entry{
			{
				Name: "people", Path: "people", Kind: plan.Directory, Files: 2,
				Bytes: 170, Share: 40, Exact: true,
				Kids: []plan.Item{{Name: "ana.md", Bytes: 85, Lines: 17}, {Name: "ben.md", Bytes: 85, Lines: 17}},
			},
			{Name: "README.md", Path: "README.md", Kind: plan.File, Bytes: 100, Lines: 20, Exact: true},
		},
	}})
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	want := `{"root":"/root",` +
		`"totals":{"files":6,"bytes":420,"lines":84,"bytesExact":true,"linesExact":true,"typesMore":0},` +
		`"types":[{"ext":".md","files":6,"share":100}],` +
		`"roles":[{"role":"docs","files":6,"lines":84,"share":100}],` +
		`"entries":[{"name":"people","path":"people","kind":"dir","depth":0,"files":2,"bytes":170,"share":40,"exact":true,` +
		`"children":[{"name":"ana.md","kind":"file","files":null,"lines":17},{"name":"ben.md","kind":"file","files":null,"lines":17}],"more":0},` +
		`{"name":"README.md","path":"README.md","kind":"file","depth":0,"bytes":100,"exact":true,"lines":20}],` +
		`"accounting":{"stopped":"none","measured":6,"notScanned":0,"skipped":0,"unknown":0,"unreadable":0,"unreadableDirs":0,"ioErrors":0,"changedDirs":0,"otherFilesystems":0,"excluded":0,"reused":0}}`
	if string(got) != want {
		t.Fatalf("document =\n%s\nwant\n%s", got, want)
	}
}

func TestEncodeStatesWhatTheRunCouldNotProve(t *testing.T) {
	t.Parallel()
	got, err := agent.Encode(agent.Request{Root: "/r", Limit: 1500 * time.Millisecond, View: plan.View{
		Totals: plan.Totals{
			Files: 9, Bytes: 400, BytesExact: false, Lines: 12, LinesExact: false,
			Measured: 3, Skipped: 1, Unknown: 2, Unreadable: 1, UnreadableDirs: 2, IOErrors: 6, ChangedDirs: 5, OtherFilesystems: 3, Reused: 2,
			Excluded: 4, Exclude: []string{"a", "*.log"},
			Stopped: scan.StopDeadline, StoppedPhase: scan.PhaseCount,
			Filesystem: &scan.Filesystem{Total: 1000, Used: 400, Avail: 500},
			Roles:      []plan.RoleShare{{Role: role.Source, Files: 7, Lines: 12, Share: 100}, {Role: role.Other, Files: 2, Lines: -1}},
		},
		Entries: []plan.Entry{
			{
				Name: "deep", Path: "deep", Kind: plan.Directory, Files: 4, Bytes: 300,
				Share: 75, Exact: false,
				Kids: []plan.Item{{Name: "sub", Dir: true, Files: 3}, {Name: "a.md", Lines: -1}},
				More: 2,
			},
			{Name: "open.md", Path: "open.md", Kind: plan.File, Bytes: 100, Exact: true, Lines: -1},
			{Kind: plan.Folded, Files: 2, Bytes: 50, Share: 12, Folded: []string{"a", "b"}},
		},
	}})
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	for _, want := range []string{
		`"bytesExact":false`,
		`"linesExact":false`,
		`"stopped":"count","cause":"deadline","limit":"1.5s"`,
		`"measured":3,"notScanned":3,"skipped":1,"unknown":2,"unreadable":1,"unreadableDirs":2,"ioErrors":6,"changedDirs":5,"otherFilesystems":3,"excluded":4,"exclude":["a","*.log"],"reused":2`,
		`{"name":"sub","kind":"dir","files":3,"lines":null,"exact":false}`,
		`{"name":"a.md","kind":"file","files":null,"lines":null}`,
		`"kind":"file","depth":0,"bytes":100,"exact":true,"lines":null`,
		`{"name":"+2 smaller","kind":"folded","files":2,"bytes":50,"share":12,"exact":false,"names":["a","b"],"more":0}`,
		`"filesystem":{"total":1000,"used":400,"avail":500}`,
		`"roles":[{"role":"source","files":7,"lines":12,"share":100},{"role":"other","files":2,"lines":null,"share":null}]`,
	} {
		if !strings.Contains(string(got), want) {
			t.Fatalf("document =\n%s\nwant it to hold\n%s", got, want)
		}
	}
}

func TestEncodeEmptyViewHasNoTypes(t *testing.T) {
	t.Parallel()
	got, err := agent.Encode(agent.Request{Root: "/r", View: plan.View{}})
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	for _, want := range []string{`"types":[]`, `"roles":[]`, `"entries":[]`, `"stopped":"none"`} {
		if !strings.Contains(string(got), want) {
			t.Fatalf("document = %s, want it to hold %s", got, want)
		}
	}
}

func TestEncodeRejectsAnEntryWithoutAKind(t *testing.T) {
	t.Parallel()
	_, err := agent.Encode(agent.Request{View: plan.View{Entries: []plan.Entry{{Name: "x", Kind: 9}}}})
	if err == nil || !strings.Contains(err.Error(), `entry "x" has no kind`) {
		t.Fatalf("err = %v, want the unknown kind", err)
	}
}

// TestEncodeStatesPhaseFour proves the inspect object carries every fact of
// the pass with the plan's share rule, nulls for what it did not prove, and
// the accounting of a pass the deadline cut.
func TestEncodeStatesPhaseFour(t *testing.T) {
	t.Parallel()
	facts := &inspect.Result{
		Kinds: []inspect.KindFacts{
			{
				Kind: inspect.Text, Files: 3, Bytes: 300, Extensions: []inspect.Extension{{Ext: ".md", Files: 3}},
				Words:    &inspect.Words{Files: 2, Words: 40},
				Markdown: &inspect.Markdown{Files: 2, Links: 5, Broken: 1, Tasks: 2, Unlinked: -1},
			},
			{Kind: inspect.Image, Files: 2, Bytes: 100, Extensions: []inspect.Extension{{Ext: ".png", Files: 2}}, Pixels: &inspect.Pixels{}},
			{
				Kind: inspect.Archive, Files: 1, Bytes: 50, Extensions: []inspect.Extension{{Ext: ".zip", Files: 1}},
				Zip: &inspect.Zip{Archives: 1, Entries: 4, Unpacked: 900},
			},
			{Kind: inspect.Code, Files: 1, Bytes: 10, Extensions: []inspect.Extension{{Ext: ".go", Files: 1}}, Go: &inspect.Go{Modules: 1, Packages: 1, Untested: 1, Files: 1}},
			{Kind: inspect.Other, Files: 9, Bytes: 1, Extensions: []inspect.Extension{{Ext: "", Files: 1}}, ExtensionsMore: 8},
		},
		Duplicates: inspect.Duplicates{
			Files: 9, Bytes: 450, Unhashed: 3,
			Groups:     []inspect.Group{{Size: 50, Sum: "ab", Paths: []string{"a.png", "b/a.png"}, More: 1}},
			GroupsMore: 7,
			Where:      []inspect.Place{{Path: "b", Files: 1, Bytes: 50}},
			WhereMore:  4,
		},
		Notes: []inspect.Note{
			{Kind: inspect.Image, Quantity: 450, Unit: inspect.UnitBytes, What: "duplicated in 9 files", Where: []inspect.Location{{Path: "b", Count: 50}}, More: 4},
			{Kind: inspect.Text, Quantity: 2, Unit: inspect.UnitTasks, What: "open tasks", Where: []inspect.Location{{Path: ".", Count: 2}}},
		},
		Inspected:   8,
		Bytes:       461,
		Unreadable:  1,
		Vanished:    2,
		SkippedDirs: 3,
		Stopped:     scan.StopDeadline,
	}
	got, err := agent.Encode(agent.Request{Root: "/r", Limit: 2 * time.Second, Inspect: facts, View: plan.View{
		Totals: plan.Totals{Files: 10, Bytes: 1000, BytesExact: true, LinesExact: true},
	}})
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	for _, want := range []string{
		`"inspect":{"unreadable":1,"vanished":2,"skippedDirs":3,` +
			`"kinds":[{"kind":"text","files":3,"bytes":300,"share":30,"extensions":[{"ext":".md","files":3}],"extensionsMore":0,` +
			`"facts":{"words":{"files":2,"words":40},"markdown":{"files":2,"links":5,"brokenLinks":1,"uncheckedLinks":0,"openTasks":2,"unlinked":null}}},`,
		`{"kind":"image","files":2,"bytes":100,"share":10,"extensions":[{"ext":".png","files":2}],"extensionsMore":0,"facts":{"pixels":{"decoded":0,"min":null,"max":null}}}`,
		`"facts":{"zip":{"archives":1,"entries":4,"unpackedBytes":900}}`,
		`"facts":{"go":{"modules":1,"packages":1,"untested":1,"files":1,"paired":0}}`,
		`{"kind":"other","files":9,"bytes":1,"share":0,"extensions":[{"ext":"","files":1}],"extensionsMore":8}`,
		`"duplicates":{"files":9,"bytes":450,"exact":false,"unhashed":3,"groups":[{"bytes":50,"sha256":"ab","paths":["a.png","b/a.png"],"more":1}],"groupsMore":7,` +
			`"where":[{"path":"b","files":1,"bytes":50}],"whereMore":4}`,
		`"notes":[{"kind":"image","quantity":450,"unit":"bytes","what":"duplicated in 9 files","where":[{"path":"b","count":50}],"more":4},` +
			`{"kind":"text","quantity":2,"unit":"tasks","what":"open tasks","where":[{"path":".","count":2}],"more":0}]}`,
		`"stopped":"inspect","cause":"deadline","limit":"2s"`,
		`"inspected":8,"notInspected":2}`,
	} {
		if !strings.Contains(string(got), want) {
			t.Fatalf("document =\n%s\nwant it to hold\n%s", got, want)
		}
	}
}

// TestEncodeNamesTheEarliestPhaseThatStopped proves a cut walk or count wins
// over phase 3, an interrupt is named as the cause with no limit, and a
// finished pass with nothing to say still states its accounting and empty
// lists.
func TestEncodeNamesTheEarliestPhaseThatStopped(t *testing.T) {
	t.Parallel()
	cut := &inspect.Result{Stopped: scan.StopDeadline}
	for _, tt := range []struct {
		totals plan.Totals
		facts  *inspect.Result
		want   string
	}{
		{plan.Totals{Stopped: scan.StopDeadline, StoppedPhase: scan.PhaseWalk}, cut, `"stopped":"walk","cause":"deadline","limit":"2s"`},
		{plan.Totals{Stopped: scan.StopInterrupt, StoppedPhase: scan.PhaseCount}, cut, `"stopped":"count","cause":"interrupt","measured"`},
		{plan.Totals{}, &inspect.Result{Stopped: scan.StopInterrupt}, `"stopped":"inspect","cause":"interrupt","measured"`},
		{plan.Totals{}, nil, `"accounting":{"stopped":"none","measured"`},
		{plan.Totals{Files: 2}, &inspect.Result{Inspected: 2}, `"inspected":2,"notInspected":0`},
		{plan.Totals{}, &inspect.Result{}, `"inspect":{"unreadable":0,"vanished":0,"skippedDirs":0,"kinds":[],"duplicates":{"files":0,"bytes":0,"exact":false,"unhashed":0,"groups":[],"groupsMore":0,"where":[],"whereMore":0},"notes":[]}`},
		{plan.Totals{Files: 3}, &inspect.Result{Inspected: 5}, `"inspected":5,"notInspected":null}`},
		{plan.Totals{Files: 3}, &inspect.Result{Inspected: 3}, `"inspected":3,"notInspected":0}`},
	} {
		got, err := agent.Encode(agent.Request{Root: "/r", Limit: 2 * time.Second, View: plan.View{Totals: tt.totals}, Inspect: tt.facts})
		if err != nil {
			t.Fatalf("Encode: %v", err)
		}
		if !strings.Contains(string(got), tt.want) {
			t.Fatalf("document =\n%s\nwant it to hold %s", got, tt.want)
		}
	}
}

// TestEncodeStatesWhatIsHot proves the activity key: counts only for a log read
// whole, null churn for a fallback ranking and for a binary change, whose
// commits stay, and a cut log naming phase 3 and its cause.
func TestEncodeStatesWhatIsHot(t *testing.T) {
	t.Parallel()
	ranked := &activity.Result{
		Source: activity.SourceGit, Git: activity.GitOK, Commits: 3, SkippedBots: 1,
		Top:     []activity.Ranked{{Path: "a.go", Bytes: 10, Churn: 8, Commits: 2, Tests: 1}, {Path: "logo.png", Bytes: 9, Churn: -1, Commits: 3, Tests: -1}},
		TopMore: 4, Anchors: []string{"README.md"},
	}
	cut := &activity.Result{
		Source: activity.SourceMtime, Git: activity.GitCut, Stopped: scan.StopInterrupt,
		Top: []activity.Ranked{{Path: "b.go", Bytes: 3, Churn: -1, Commits: -1}, {Path: "c.png", Bytes: 4, Churn: -1, Commits: -1, Tests: -1}},
	}
	for _, tt := range []struct {
		hot  *activity.Result
		want []string
	}{
		{ranked, []string{
			`"activity":{"source":"git","git":"ok","commits":3,"skippedBots":1,"skippedMass":0,` +
				`"files":[{"path":"a.go","bytes":10,"churn":8,"commits":2,"tests":1},{"path":"logo.png","bytes":9,"churn":null,"commits":3,"tests":null}],` +
				`"filesMore":4,"anchors":["README.md"],"anchorsMore":0}`,
			`"stopped":"none"`,
		}},
		{cut, []string{
			`"activity":{"source":"mtime","git":"cut","commits":null,"skippedBots":null,"skippedMass":null,` +
				`"files":[{"path":"b.go","bytes":3,"churn":null,"commits":null,"tests":0},{"path":"c.png","bytes":4,"churn":null,"commits":null,"tests":null}],` +
				`"filesMore":0,"anchors":[],"anchorsMore":0}`,
			`"stopped":"inspect","cause":"interrupt","measured"`,
		}},
	} {
		got, err := agent.Encode(agent.Request{Root: "/r", View: plan.View{}, Inspect: &inspect.Result{}, Activity: tt.hot})
		if err != nil {
			t.Fatalf("Encode: %v", err)
		}
		for _, want := range tt.want {
			if !strings.Contains(string(got), want) {
				t.Fatalf("document =\n%s\nwant it to hold\n%s", got, want)
			}
		}
	}
}
