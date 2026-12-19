package translate

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// fakeClaude points a Claude at testdata/fakeclaude.sh, which prints
// out, writes stderr and exits with code, and returns the path of the
// file it records argv and stdin to.
func fakeClaude(t *testing.T, model, out, stderr string, code int) (Claude, string) {
	t.Helper()
	bin, err := filepath.Abs("testdata/fakeclaude.sh")
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "log")
	t.Setenv("FAKE_LOG", log)
	t.Setenv("FAKE_OUT", out)
	t.Setenv("FAKE_ERR", stderr)
	t.Setenv("FAKE_CODE", strconv.Itoa(code))
	return Claude{Bin: bin, Model: model}, log
}

// cliOut wraps a structured result the way claude -p --output-format
// json does on success.
func cliOut(t *testing.T, structured any) string {
	t.Helper()
	s, err := json.Marshal(structured)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(map[string]any{
		"type": "result", "subtype": "success", "is_error": false,
		"result": string(s), "structured_output": json.RawMessage(s),
		"num_turns": 3, "total_cost_usd": 0.01,
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func sampleBubbles() []Bubble {
	return []Bubble{
		{ID: "001-01", Page: "001.jpg", EN: "HELLO THERE"},
		{ID: "001-02", Page: "001.jpg", EN: "WHO ARE YOU?"},
	}
}

func translateReq(t *testing.T) TranslateRequest {
	return TranslateRequest{Dir: t.TempDir(), Style: "STYLE-MARKER: casual voice", Bubbles: sampleBubbles()}
}

func readLog(t *testing.T, path string) (args []string, stdin string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	head, stdin, ok := strings.Cut(string(b), "--- stdin ---\n")
	if !ok {
		t.Fatalf("log has no stdin marker: %q", b)
	}
	return strings.Split(strings.TrimSuffix(head, "\n"), "\n"), stdin
}

// hasPair reports whether flag is directly followed by value in args.
func hasPair(args []string, flag, value string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag && args[i+1] == value {
			return true
		}
	}
	return false
}

func contains(args []string, s string) bool {
	for _, a := range args {
		if a == s {
			return true
		}
	}
	return false
}

func okTexts() map[string]any {
	return map[string]any{"texts": []map[string]any{
		{"id": "001-01", "vi": "CHÀO", "skip": false},
		{"id": "001-02", "vi": "MÀY LÀ AI?", "skip": false},
	}}
}

func TestClaude_ArgsAndPrompt(t *testing.T) {
	for _, model := range []string{"", "m"} {
		c, log := fakeClaude(t, model, cliOut(t, okTexts()), "", 0)
		r := translateReq(t)
		if _, err := c.Translate(context.Background(), r); err != nil {
			t.Fatalf("model %q: %v", model, err)
		}
		args, stdin := readLog(t, log)
		abs, _ := filepath.Abs(r.Dir)
		for _, f := range []string{"-p", "--no-session-persistence", "--strict-mcp-config", "--json-schema"} {
			if !contains(args, f) {
				t.Errorf("model %q: missing %s in %q", model, f, args)
			}
		}
		for _, p := range [][2]string{{"--output-format", "json"}, {"--tools", "Read"}, {"--add-dir", abs}, {"--setting-sources", ""}} {
			if !hasPair(args, p[0], p[1]) {
				t.Errorf("model %q: missing %s %s in %q", model, p[0], p[1], args)
			}
		}
		if got := hasPair(args, "--model", "m"); got != (model != "") {
			t.Errorf("model %q: --model m present = %v", model, got)
		}
		if model == "" && contains(args, "--model") {
			t.Errorf("--model passed with empty Model: %q", args)
		}
		for _, want := range []string{"STYLE-MARKER: casual voice", "001-01", "001-02", filepath.Join(abs, "src", "001.jpg"), TargetLang} {
			if !strings.Contains(stdin, want) {
				t.Errorf("model %q: prompt lacks %q", model, want)
			}
		}
		if strings.Contains(strings.Join(args, " "), "HELLO THERE") {
			t.Error("bubble text went on argv, not stdin")
		}
	}
}

func TestClaude_ParsesTexts(t *testing.T) {
	c, _ := fakeClaude(t, "", cliOut(t, okTexts()), "", 0)
	texts, err := c.Translate(context.Background(), translateReq(t))
	if err != nil {
		t.Fatal(err)
	}
	want := []Text{{ID: "001-01", VI: "CHÀO"}, {ID: "001-02", VI: "MÀY LÀ AI?"}}
	if len(texts) != 2 || texts[0] != want[0] || texts[1] != want[1] {
		t.Fatalf("got %+v, want %+v", texts, want)
	}
}

func TestClaude_ParsesResultWhenStructuredOutputMissing(t *testing.T) {
	s, _ := json.Marshal(okTexts())
	out, _ := json.Marshal(map[string]any{"type": "result", "subtype": "success", "is_error": false, "result": string(s)})
	c, _ := fakeClaude(t, "", string(out), "", 0)
	texts, err := c.Translate(context.Background(), translateReq(t))
	if err != nil || len(texts) != 2 {
		t.Fatalf("got %+v, %v", texts, err)
	}
}

func TestClaude_RejectsMissingIDs(t *testing.T) {
	c, _ := fakeClaude(t, "", cliOut(t, map[string]any{"texts": []map[string]any{
		{"id": "001-01", "vi": "CHÀO", "skip": false},
	}}), "", 0)
	_, err := c.Translate(context.Background(), translateReq(t))
	if err == nil || !strings.Contains(err.Error(), "001-02") {
		t.Fatalf("want error naming 001-02, got %v", err)
	}
}

func TestClaude_RejectsUnknownIDs(t *testing.T) {
	texts := okTexts()
	texts["texts"] = append(texts["texts"].([]map[string]any), map[string]any{"id": "009-09", "vi": "X", "skip": false})
	c, _ := fakeClaude(t, "", cliOut(t, texts), "", 0)
	_, err := c.Translate(context.Background(), translateReq(t))
	if err == nil || !strings.Contains(err.Error(), "009-09") {
		t.Fatalf("want error naming 009-09, got %v", err)
	}
}

func TestClaude_RejectsDuplicateAndEmptyTexts(t *testing.T) {
	cases := map[string][]map[string]any{
		"duplicate": {
			{"id": "001-01", "vi": "CHÀO", "skip": false},
			{"id": "001-01", "vi": "CHÀO", "skip": false},
			{"id": "001-02", "vi": "AI?", "skip": false},
		},
		"empty": {
			{"id": "001-01", "vi": "CHÀO", "skip": false},
			{"id": "001-02", "vi": "  ", "skip": false},
		},
	}
	for name, texts := range cases {
		c, _ := fakeClaude(t, "", cliOut(t, map[string]any{"texts": texts}), "", 0)
		if _, err := c.Translate(context.Background(), translateReq(t)); err == nil {
			t.Errorf("%s: want error", name)
		}
	}
	// A skipped bubble may have empty text.
	c, _ := fakeClaude(t, "", cliOut(t, map[string]any{"texts": []map[string]any{
		{"id": "001-01", "vi": "CHÀO", "skip": false},
		{"id": "001-02", "vi": "", "skip": true},
	}}), "", 0)
	if _, err := c.Translate(context.Background(), translateReq(t)); err != nil {
		t.Errorf("skipped empty text: %v", err)
	}
}

func TestClaude_ErrorCarriesStderr(t *testing.T) {
	c, _ := fakeClaude(t, "", "", "usage limit reached\n", 1)
	_, err := c.Translate(context.Background(), translateReq(t))
	if err == nil || !strings.Contains(err.Error(), "usage limit") {
		t.Fatalf("want error with stderr, got %v", err)
	}
}

func TestClaude_IsErrorTrueIsAnError(t *testing.T) {
	out, _ := json.Marshal(map[string]any{
		"type": "result", "subtype": "error_during_execution", "is_error": true,
		"result": "Not logged in",
	})
	c, _ := fakeClaude(t, "", string(out), "", 0)
	_, err := c.Translate(context.Background(), translateReq(t))
	if err == nil || !strings.Contains(err.Error(), "Not logged in") {
		t.Fatalf("want error with result, got %v", err)
	}
}

func reviewReq(t *testing.T) ReviewRequest {
	return ReviewRequest{
		Dir: t.TempDir(), Style: "STYLE-MARKER", Bubbles: sampleBubbles(),
		Texts: []Text{{ID: "001-01", VI: "CHÀO"}, {ID: "001-02", VI: "MÀY LÀ AI?"}},
		Fits:  []Fit{{ID: "001-01", Size: 18, Fit: true}, {ID: "001-02", Size: 7, Fit: false}},
	}
}

func TestClaude_ReviewParses(t *testing.T) {
	c, log := fakeClaude(t, "", cliOut(t, map[string]any{
		"fixes": []map[string]any{{"id": "001-02", "vi": "AI ĐÓ?", "reason": "did not fit"}},
		"hold":  false, "reasons": []string{},
	}), "", 0)
	r := reviewReq(t)
	res, err := c.Review(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	if res.Hold || len(res.Reasons) != 0 || len(res.Fixes) != 1 ||
		res.Fixes[0] != (Fix{ID: "001-02", VI: "AI ĐÓ?", Reason: "did not fit"}) {
		t.Fatalf("got %+v", res)
	}
	_, stdin := readLog(t, log)
	abs, _ := filepath.Abs(r.Dir)
	for _, want := range []string{"STYLE-MARKER", "MÀY LÀ AI?", `"fit":false`, filepath.Join(abs, "out", "001.jpg"), filepath.Join(abs, "src", "001.jpg")} {
		if !strings.Contains(stdin, want) {
			t.Errorf("review prompt lacks %q", want)
		}
	}
}

func TestClaude_ReviewRejectsUnknownFixID(t *testing.T) {
	c, _ := fakeClaude(t, "", cliOut(t, map[string]any{
		"fixes": []map[string]any{{"id": "007-01", "vi": "X", "reason": "r"}},
		"hold":  false, "reasons": []string{},
	}), "", 0)
	_, err := c.Review(context.Background(), reviewReq(t))
	if err == nil || !strings.Contains(err.Error(), "007-01") {
		t.Fatalf("want error naming 007-01, got %v", err)
	}
}

func TestClaude_ReviewPromptUsesOutNames(t *testing.T) {
	c, log := fakeClaude(t, "", cliOut(t, map[string]any{"fixes": []any{}, "hold": false, "reasons": []string{}}), "", 0)
	r := reviewReq(t)
	for i := range r.Bubbles {
		r.Bubbles[i].Page = "001.webp"
	}
	r.OutNames = map[string]string{"001.webp": "001.png"}
	if _, err := c.Review(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	_, stdin := readLog(t, log)
	abs, _ := filepath.Abs(r.Dir)
	if !strings.Contains(stdin, filepath.Join(abs, "out", "001.png")) {
		t.Error("review prompt does not name the lettered page out/001.png")
	}
	if strings.Contains(stdin, filepath.Join(abs, "out", "001.webp")) {
		t.Error("review prompt names out/001.webp, which is not written")
	}
}

func TestClaude_RunsFromTempDir(t *testing.T) {
	c, _ := fakeClaude(t, "", cliOut(t, okTexts()), "", 0)
	pwd := filepath.Join(t.TempDir(), "pwd")
	t.Setenv("FAKE_PWD", pwd)
	if _, err := c.Translate(context.Background(), translateReq(t)); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(pwd)
	if err != nil {
		t.Fatal(err)
	}
	want, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(got)) != want {
		t.Errorf("claude ran in %q, want %q", strings.TrimSpace(string(got)), want)
	}
}

func TestClaude_ReviewEmptyFixMeansSkip(t *testing.T) {
	c, _ := fakeClaude(t, "", cliOut(t, map[string]any{
		"fixes": []map[string]any{{"id": "001-02", "vi": "", "reason": "no text there"}},
		"hold":  false, "reasons": []string{},
	}), "", 0)
	res, err := c.Review(context.Background(), reviewReq(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Fixes) != 1 || res.Fixes[0].ID != "001-02" || res.Fixes[0].VI != "" {
		t.Fatalf("got %+v", res)
	}
}
