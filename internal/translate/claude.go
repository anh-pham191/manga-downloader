package translate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// TranslateRequest is one chapter to translate. Dir is the chapter's
// work folder; its pages are in Dir/src.
type TranslateRequest struct {
	Dir, Style string
	Lines      []TextLine
}

// ReviewRequest is one lettered chapter to review. The English pages are
// in Dir/src and the lettered ones in Dir/out, named by OutNames (source
// page → out page); a page missing from it keeps its source name.
type ReviewRequest struct {
	Dir, Style string
	Bubbles    []Bubble
	Texts      []Text
	Fits       []Fit
	OutNames   map[string]string
}

// Translator translates and reviews whole chapters. Translate groups the
// lines into blocks and translates each block.
type Translator interface {
	Translate(ctx context.Context, r TranslateRequest) ([]Block, error)
	Review(ctx context.Context, r ReviewRequest) (ReviewResult, error)
}

// Claude runs each call as its own headless `claude -p`, so no chapter
// sees another's context. Bin defaults to "claude"; an empty Model
// leaves the CLI's default.
type Claude struct {
	Bin, Model string
}

// callTimeout bounds one call; a chapter's call reads every page, which
// takes minutes, but a stuck CLI must not hold a worker for ever.
const callTimeout = 10 * time.Minute

// Translate returns the model's blocks, checked against r.Lines.
func (c Claude) Translate(ctx context.Context, r TranslateRequest) ([]Block, error) {
	dir, err := filepath.Abs(r.Dir)
	if err != nil {
		return nil, err
	}
	prompt, err := translatePrompt(dir, r)
	if err != nil {
		return nil, fmt.Errorf("translate prompt: %w", err)
	}
	raw, err := c.run(ctx, dir, translateSchema, prompt)
	if err != nil {
		return nil, fmt.Errorf("translate: %w", err)
	}
	var reply translateReply
	if err := json.Unmarshal(raw, &reply); err != nil {
		return nil, fmt.Errorf("translate: reply: %w", err)
	}
	blocks := make([]Block, len(reply.Blocks))
	for i, b := range reply.Blocks {
		blocks[i] = Block{Lines: b.Lines, VI: b.VI, Skip: b.Skip}
	}
	if err := checkBlocks(r.Lines, blocks); err != nil {
		return nil, err
	}
	return blocks, nil
}

// Review returns the reviewer's fixes and hold verdict for a chapter.
func (c Claude) Review(ctx context.Context, r ReviewRequest) (ReviewResult, error) {
	dir, err := filepath.Abs(r.Dir)
	if err != nil {
		return ReviewResult{}, err
	}
	prompt, err := reviewPrompt(dir, r)
	if err != nil {
		return ReviewResult{}, fmt.Errorf("review prompt: %w", err)
	}
	raw, err := c.run(ctx, dir, reviewSchema, prompt)
	if err != nil {
		return ReviewResult{}, fmt.Errorf("review: %w", err)
	}
	var reply reviewReply
	if err := json.Unmarshal(raw, &reply); err != nil {
		return ReviewResult{}, fmt.Errorf("review: reply: %w", err)
	}
	return checkReview(r.Bubbles, reply)
}

// cliResult is the part of `claude -p --output-format json` that matters
// here. structured_output holds the reply matching --json-schema; result
// holds the same reply as text, or the error message when is_error is set.
type cliResult struct {
	Subtype          string          `json:"subtype"`
	IsError          bool            `json:"is_error"`
	Result           string          `json:"result"`
	StructuredOutput json.RawMessage `json:"structured_output"`
}

// run makes one call and returns the structured reply. The prompt goes
// on stdin because a chapter's lines can pass the argv size limit.
func (c Claude) run(ctx context.Context, dir, schema, prompt string) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()

	bin := c.Bin
	if bin == "" {
		bin = "claude"
	}
	// Only Read, only inside the chapter folder, and no MCP servers: the
	// model needs to see the pages and nothing else. An empty
	// --setting-sources and a neutral working folder keep the user's
	// CLAUDE.md, settings and hooks (and any project's) out of the call;
	// the prompts name pages by absolute path, so the folder is not needed.
	args := []string{
		"-p",
		"--output-format", "json",
		"--json-schema", schema,
		"--no-session-persistence",
		"--strict-mcp-config",
		"--setting-sources", "",
		"--tools", "Read",
		"--add-dir", dir,
	}
	if c.Model != "" {
		args = append(args, "--model", c.Model)
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = os.TempDir()
	cmd.Stdin = strings.NewReader(prompt)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	runErr := cmd.Run()

	var res cliResult
	parsed := json.Unmarshal(stdout.Bytes(), &res) == nil

	if runErr != nil {
		if ctx.Err() != nil {
			runErr = fmt.Errorf("%w (%w)", runErr, ctx.Err())
		}
		msg := strings.TrimSpace(stderr.String())
		if parsed && res.Result != "" {
			msg = strings.TrimSpace(msg + "\n" + res.Result)
		}
		if msg == "" {
			return nil, fmt.Errorf("claude: %w", runErr)
		}
		return nil, fmt.Errorf("claude: %w: %s", runErr, msg)
	}
	if !parsed {
		return nil, fmt.Errorf("claude: output is not JSON: %.200q", stdout.String())
	}
	if res.IsError {
		return nil, fmt.Errorf("claude reported an error (%s): %s", res.Subtype, strings.TrimSpace(res.Result))
	}
	if s := bytes.TrimSpace(res.StructuredOutput); len(s) > 0 && !bytes.Equal(s, []byte("null")) {
		return s, nil
	}
	if s := strings.TrimSpace(res.Result); json.Valid([]byte(s)) && strings.HasPrefix(s, "{") {
		return json.RawMessage(s), nil
	}
	return nil, errors.New("claude: reply has no structured output")
}

// checkTexts holds texts to bubbles: every id exactly once, no others,
// and text for every bubble not skipped. The result is in bubble order.
func checkTexts(bubbles []Bubble, got []textJSON) ([]Text, error) {
	byID := map[string]textJSON{}
	var unknown, dup, empty []string
	known := idSet(bubbles)
	for _, t := range got {
		switch {
		case !known[t.ID]:
			unknown = append(unknown, t.ID)
		case hasKey(byID, t.ID):
			dup = append(dup, t.ID)
		default:
			byID[t.ID] = t
			if !t.Skip && strings.TrimSpace(t.VI) == "" {
				empty = append(empty, t.ID)
			}
		}
	}
	var missing []string
	out := make([]Text, 0, len(bubbles))
	for _, b := range bubbles {
		t, ok := byID[b.ID]
		if !ok {
			missing = append(missing, b.ID)
			continue
		}
		out = append(out, Text{ID: t.ID, VI: strings.TrimSpace(t.VI), Skip: t.Skip})
	}
	if err := problems([]idProblem{
		{"missing ids", missing},
		{"unknown ids", unknown},
		{"repeated ids", dup},
		{"empty text for", empty},
	}); err != nil {
		return nil, fmt.Errorf("translate: %w", err)
	}
	return out, nil
}

// checkReview holds fixes to known bubbles, one per bubble. A fix with
// empty text means the bubble is not text after all (a false detection)
// and is left as the original art.
func checkReview(bubbles []Bubble, got reviewReply) (ReviewResult, error) {
	known := idSet(bubbles)
	seen := map[string]bool{}
	var unknown, dup []string
	res := ReviewResult{Hold: got.Hold}
	for _, f := range got.Fixes {
		switch {
		case !known[f.ID]:
			unknown = append(unknown, f.ID)
		case seen[f.ID]:
			dup = append(dup, f.ID)
		default:
			seen[f.ID] = true
			res.Fixes = append(res.Fixes, Fix{ID: f.ID, VI: strings.TrimSpace(f.VI), Reason: f.Reason})
		}
	}
	if err := problems([]idProblem{
		{"fixes for unknown ids", unknown},
		{"repeated fixes for", dup},
	}); err != nil {
		return ReviewResult{}, fmt.Errorf("review: %w", err)
	}
	for _, r := range got.Reasons {
		if r = strings.TrimSpace(r); r != "" {
			res.Reasons = append(res.Reasons, r)
		}
	}
	// A HELD marker with an empty body tells the owner nothing.
	if res.Hold && len(res.Reasons) == 0 {
		res.Reasons = []string{"reviewer held the chapter without giving a reason"}
	}
	return res, nil
}

func idSet(bubbles []Bubble) map[string]bool {
	m := make(map[string]bool, len(bubbles))
	for _, b := range bubbles {
		m[b.ID] = true
	}
	return m
}

func hasKey[V any](m map[string]V, k string) bool {
	_, ok := m[k]
	return ok
}

// idProblem is one kind of fault in a reply and the ids it affects.
type idProblem struct {
	label string
	ids   []string
}

// problems joins every non-empty list into one error, so a bad reply is
// reported whole rather than one fault per rerun.
func problems(ps []idProblem) error {
	var parts []string
	for _, p := range ps {
		if len(p.ids) == 0 {
			continue
		}
		ids := append([]string(nil), p.ids...)
		sort.Strings(ids)
		parts = append(parts, p.label+" "+strings.Join(ids, ", "))
	}
	if len(parts) == 0 {
		return nil
	}
	return errors.New(strings.Join(parts, "; "))
}
