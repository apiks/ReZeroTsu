// Package archcheck holds source-scanning tests for mechanical rules that reviews kept catching by hand.
// It has no production code; the checks run as part of `go test ./...`.
package archcheck

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// directSendCalls are the discordgo methods that put a message in front of a user or read the channel to check
// whether one landed. Notification code reaches Discord only through the channel sender (see GLOSSARY.md), which
// uses the raw Discord adapter, so the shared send rules (no send after cancel, fallback, verification, detached
// "sent" writes) cannot be bypassed by one more copy of the send.
var directSendCalls = map[string]bool{
	"ChannelMessageSend":        true,
	"ChannelMessageSendComplex": true,
	"ChannelMessageSendEmbed":   true,
	"WebhookExecute":            true,
	"WebhookThreadExecute":      true,
	"UserChannelCreate":         true,
	"ChannelMessages":           true,
}

// sendAllowedFiles may call those methods directly: the raw Discord adapter, and the files that send one-off
// replies and logs that are not notifications.
var sendAllowedFiles = map[string]bool{
	"delivery.go": true, // discordgo adapter implementation
	"webhooks.go": true, // SendBatchToChannel, used by the raw Discord adapter
	"bot.go":      true, // new-guild log message
	"messages.go": true, // ping replies
}

// checkDirectSends reports direct Discord send calls in a file that is not allowed to make them.
func checkDirectSends(fset *token.FileSet, file *ast.File, name string) []string {
	if sendAllowedFiles[filepath.Base(name)] {
		return nil
	}
	var out []string
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if ok && directSendCalls[sel.Sel.Name] {
			out = append(out, fmt.Sprintf("%s: .%s called directly; post through a channel sender (see GLOSSARY.md)",
				fset.Position(call.Pos()), sel.Sel.Name))
		}
		return true
	})
	return out
}

// checkShowNameMatching reports show names compared by ad-hoc case folding. Subscribed show names and schedule
// show names must be compared with anime_subs.MatchKey, the key the notifier, cleanup and seeding all use;
// every other spelling of the comparison drifts from it on stray whitespace or Unicode case.
func checkShowNameMatching(fset *token.FileSet, file *ast.File, _ string) []string {
	var out []string
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		pkg, ok := sel.X.(*ast.Ident)
		if !ok || pkg.Name != "strings" {
			return true
		}
		switch {
		case sel.Sel.Name == "EqualFold":
			out = append(out, fmt.Sprintf("%s: strings.EqualFold; compare show names with anime_subs.MatchKey", fset.Position(call.Pos())))
		case sel.Sel.Name == "ToLower" && mentionsShowName(call.Args):
			out = append(out, fmt.Sprintf("%s: strings.ToLower on a show name; key it with anime_subs.MatchKey", fset.Position(call.Pos())))
		}
		return true
	})
	return out
}

// mentionsShowName reports whether any argument refers to a show name: a .Show field (ShowSub) or one of the
// identifiers the commands use for show names.
func mentionsShowName(args []ast.Expr) bool {
	found := false
	for _, a := range args {
		ast.Inspect(a, func(n ast.Node) bool {
			switch v := n.(type) {
			case *ast.SelectorExpr:
				if v.Sel.Name == "Show" {
					found = true
				}
			case *ast.Ident:
				if v.Name == "showName" || v.Name == "animeInput" {
					found = true
				}
			}
			return !found
		})
	}
	return found
}

// interactionResponseCalls are the discordgo session methods that answer an interaction. Handlers in the new form
// answer through interaction.Port; only its discordgo adapter calls these.
var interactionResponseCalls = map[string]bool{
	"InteractionRespond":        true,
	"InteractionResponseEdit":   true,
	"InteractionResponseDelete": true,
	"FollowupMessageCreate":     true,
	"FollowupMessageEdit":       true,
	"FollowupMessageDelete":     true,
}

// portAdapterFile is the one file allowed to call them.
const portAdapterFile = "interaction/discordgo.go"

// responseCalls lists every interaction-response call in a file.
func responseCalls(fset *token.FileSet, file *ast.File) []string {
	var out []string
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok && interactionResponseCalls[sel.Sel.Name] {
			out = append(out, fmt.Sprintf("%s: .%s called on the session; answer through interaction.Port",
				fset.Position(call.Pos()), sel.Sel.Name))
		}
		return true
	})
	return out
}

// checkInteractionResponses reports session interaction-response calls outside the port adapter. name is the
// path relative to internal/.
func checkInteractionResponses(fset *token.FileSet, file *ast.File, name string) []string {
	if name == portAdapterFile {
		return nil
	}
	return responseCalls(fset, file)
}

// checkCommandsDeclareVisibility reports commands.Add(&commands.Command{...}) literals with no Visibility field.
// A missing declaration would silently default; the rule is that every command states who sees its replies.
func checkCommandsDeclareVisibility(fset *token.FileSet, file *ast.File, _ string) []string {
	var out []string
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) != 1 || !isCommandsAdd(call.Fun) {
			return true
		}
		unary, ok := call.Args[0].(*ast.UnaryExpr)
		if !ok {
			return true
		}
		lit, ok := unary.X.(*ast.CompositeLit)
		if !ok {
			return true
		}
		for _, el := range lit.Elts {
			if kv, ok := el.(*ast.KeyValueExpr); ok {
				if key, ok := kv.Key.(*ast.Ident); ok && key.Name == "Visibility" {
					return true
				}
			}
		}
		out = append(out, fmt.Sprintf("%s: command registered without a Visibility", fset.Position(call.Pos())))
		return true
	})
	return out
}

// isCommandsAdd matches commands.Add and, inside package commands, Add.
func isCommandsAdd(fun ast.Expr) bool {
	switch f := fun.(type) {
	case *ast.SelectorExpr:
		pkg, ok := f.X.(*ast.Ident)
		return ok && pkg.Name == "commands" && f.Sel.Name == "Add"
	case *ast.Ident:
		return f.Name == "Add"
	}
	return false
}

type check func(*token.FileSet, *ast.File, string) []string

// scanTree runs check over the non-test Go files under root (recursively). The name handed to check is the path
// relative to root, with forward slashes.
func scanTree(t *testing.T, root string, c check) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		out = append(out, c(fset, file, filepath.ToSlash(rel))...)
		return nil
	})
	if err != nil {
		t.Fatalf("scan %s: %v", root, err)
	}
	sort.Strings(out)
	return out
}

// scanDir runs check over the non-test Go files of dir (not recursive) and returns the sorted violations.
func scanDir(t *testing.T, dir string, c check) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}
	var out []string
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		fset := token.NewFileSet()
		path := filepath.Join(dir, name)
		file, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		out = append(out, c(fset, file, path)...)
	}
	sort.Strings(out)
	return out
}

func TestNotificationSendsGoThroughTheChannelSender(t *testing.T) {
	for _, v := range scanDir(t, "../bot", checkDirectSends) {
		t.Error(v)
	}
}

func TestInteractionResponsesGoThroughThePort(t *testing.T) {
	for _, v := range scanTree(t, "..", checkInteractionResponses) {
		t.Error(v)
	}
}

func TestEveryRegisteredCommandDeclaresAVisibility(t *testing.T) {
	for _, v := range scanTree(t, "../commands", checkCommandsDeclareVisibility) {
		t.Error(v)
	}
}

func TestRawMentionsAreNotUsedInUserDocs(t *testing.T) {
	for _, doc := range []string{"README.md", "docs/release-notes.md"} {
		raw, err := os.ReadFile(filepath.Join("../..", doc))
		if err != nil {
			t.Fatalf("read %s: %v", doc, err)
		}
		for _, v := range checkRawMentions(doc, string(raw)) {
			t.Error(v)
		}
	}
}

func TestRawMentionsAreFlaggedInDocs(t *testing.T) {
	text := "Run </subscription add> in a DM.\nOr </subscription add:123>.\nOr </schedule:99>.\nA quote `/schedule`.\n</p>\nKept </list:1> <!-- archcheck:allow -->\n"
	if got := checkRawMentions("x.md", text); len(got) != 3 {
		t.Errorf("violations = %d %v, want 3", len(got), got)
	}
}

func TestTextIsNotSlicedAtDiscordLengthLimits(t *testing.T) {
	for _, v := range scanTree(t, "..", checkLimitSlices) {
		t.Error(v)
	}
}

func TestShowNamesAreComparedWithMatchKey(t *testing.T) {
	for _, dir := range []string{"../bot", "../commands/animesubs"} {
		for _, v := range scanDir(t, dir, checkShowNameMatching) {
			t.Error(v)
		}
	}
}

// The detectors above must keep detecting: a scan that silently finds nothing would pass forever.
func TestDetectorsFlagViolations(t *testing.T) {
	const violating = `package bot

import "strings"

func f(s session, sub sub, showName string) {
	s.ChannelMessageSendComplex("c", nil)
	s.WebhookExecute("id", "tok", false, nil)
	_ = strings.EqualFold(sub.Show, showName)
	_ = strings.ToLower(sub.Show)
	_ = strings.ToLower(showName)
}
`
	const clean = `package bot

import "strings"

func f(role role) {
	_ = strings.ToLower(role.Name)
	_ = strings.TrimSpace(role.Name)
	sender.post(ctx, msg)
}
`
	const responding = `package roll

func f(s session, i interaction) {
	_ = s.InteractionRespond(i, nil)
	_, _ = s.InteractionResponseEdit(i, nil)
	_, _ = s.FollowupMessageCreate(i, false, nil)
	_ = ic.Reply(resp)
}
`
	const registering = `package ping

func init() {
	commands.Add(&commands.Command{Name: "a", Visibility: commands.Public})
	commands.Add(&commands.Command{Name: "b"})
	commands.Add(&commands.Command{Name: "c", Run: h})
	wg.Add(1)
}
`
	const slicing = `package bot

func f(title string, fields []int) {
	_ = title[:discord.MaxEmbedAuthorNameLength-1]
	_ = title[:discord.MaxEmbedFooterLength]
	_ = fields[:discord.MaxEmbedFields]
	_ = title[:n]
}
`
	parse := func(src string) (*token.FileSet, *ast.File) {
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, "sample.go", src, parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		return fset, file
	}
	tests := []struct {
		name  string
		src   string
		check check
		file  string
		want  int
	}{
		{"direct sends are flagged", violating, checkDirectSends, "schedule.go", 2},
		{"the raw Discord adapter may send", violating, checkDirectSends, "delivery.go", 0},
		{"EqualFold and show-name ToLower are flagged", violating, checkShowNameMatching, "schedule.go", 3},
		{"unrelated lowercasing and channel sender posts are fine", clean, checkShowNameMatching, "schedule.go", 0},
		{"channel sender posts are not direct sends", clean, checkDirectSends, "schedule.go", 0},
		{"session responses are flagged", responding, checkInteractionResponses, "commands/roll/rollnew.go", 3},
		{"the port adapter may respond", responding, checkInteractionResponses, "interaction/discordgo.go", 0},
		{"command helpers may not respond", responding, checkInteractionResponses, "commands/helpers.go", 3},
		{"port calls are not session responses", clean, checkInteractionResponses, "commands/roll/rollnew.go", 0},
		{"a command without Visibility is flagged", registering, checkCommandsDeclareVisibility, "x.go", 2},
		{"text sliced at a Discord length limit is flagged, a count limit is not", slicing, checkLimitSlices, "x.go", 2},
		{"unrelated slices are fine", clean, checkLimitSlices, "x.go", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fset, file := parse(tt.src)
			if got := tt.check(fset, file, tt.file); len(got) != tt.want {
				t.Errorf("violations = %d %v, want %d", len(got), got, tt.want)
			}
		})
	}
}

// allowMarker on a line (or inside a comment) exempts that line from a check, for the places that must quote a
// name the check would otherwise reject, such as a bson aggregation expression or a raw mention in the docs.
const allowMarker = "archcheck:allow"

// allowedLines is the set of lines of file that carry allowMarker in a comment.
func allowedLines(fset *token.FileSet, file *ast.File) map[int]bool {
	allowed := map[int]bool{}
	for _, g := range file.Comments {
		for _, c := range g.List {
			if strings.Contains(c.Text, allowMarker) {
				allowed[fset.Position(c.End()).Line] = true
			}
		}
	}
	return allowed
}

// rawMention matches Discord's own command-mention syntax, "</subscription add:123>" or "</schedule:123>", and the
// same without its ID. Markdown shows it as junk; a document quotes the command as `/subscription add`. A plain
// HTML closing tag such as </p> has no space and no ID, so it does not match.
var rawMention = regexp.MustCompile(`</[\w-]+(?: [\w-]+)+(?::\d+)?>|</[\w-]+:\d+>`)

// checkRawMentions reports the lines of a Markdown document that contain Discord's raw command-mention syntax. A
// line carrying archcheck:allow is exempt.
func checkRawMentions(name, text string) []string {
	var out []string
	for i, line := range strings.Split(text, "\n") {
		if strings.Contains(line, allowMarker) {
			continue
		}
		if m := rawMention.FindString(line); m != "" {
			out = append(out, fmt.Sprintf("%s:%d: contains the raw Discord mention %q; write the command as `/name` instead", name, i+1, m))
		}
	}
	return out
}

// checkLimitSlices reports a string sliced at a Discord length limit (s[:discord.MaxEmbedDescriptionLength-1]).
// Discord counts UTF-16 units and the slice counts bytes, so it cuts early and can split a character. Use
// discord.Fit or discord.Head.
func checkLimitSlices(fset *token.FileSet, file *ast.File, name string) []string {
	var out []string
	ast.Inspect(file, func(n ast.Node) bool {
		s, ok := n.(*ast.SliceExpr)
		if !ok {
			return true
		}
		for _, bound := range []ast.Expr{s.Low, s.High, s.Max} {
			if bound != nil && mentionsLengthLimit(bound) {
				out = append(out, fmt.Sprintf("%s:%d: sliced at a Discord length limit; cut with discord.Fit or discord.Head",
					name, fset.Position(s.Pos()).Line))
				break
			}
		}
		return true
	})
	return out
}

// mentionsLengthLimit reports whether e refers to a discord.Max...Length constant.
func mentionsLengthLimit(e ast.Expr) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "discord" &&
				strings.HasPrefix(sel.Sel.Name, "Max") && strings.HasSuffix(sel.Sel.Name, "Length") {
				found = true
			}
		}
		return !found
	})
	return found
}
