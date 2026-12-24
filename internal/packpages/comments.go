package packpages

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"

	"github.com/anhpham/downloader/internal/comments"
)

// jsonComment is one entry of a chapter's comments.json. Page 0 is a
// comment on the whole chapter; any other page number is a comment on
// that page.
type jsonComment struct {
	Page    int         `json:"page"`
	Name    string      `json:"name"`
	Body    string      `json:"body"`
	Replies []jsonReply `json:"replies"`
}

type jsonReply struct {
	Name string `json:"name"`
	To   string `json:"to"`
	Body string `json:"body"`
}

// loadComments reads a comments.json into the comments page's order:
// chapter comments first, then page comments by page, each group in
// file order. A page comment's body opens with "[Trang N] " so a reader
// can tell which page it is about; replies carry no prefix. Text the
// renderer cannot draw is dropped (comments.DropUndrawable). A missing
// file means no comments.
func loadComments(p string) ([]comments.Comment, error) {
	raw, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var in []jsonComment
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, fmt.Errorf("%s: %w", commentsFile, err)
	}
	for i, c := range in {
		if c.Page < 0 {
			return nil, fmt.Errorf("%s: comment %d has page %d; want 0 (whole chapter) or a page number", commentsFile, i+1, c.Page)
		}
	}
	sort.SliceStable(in, func(i, j int) bool { return in[i].Page < in[j].Page })

	out := make([]comments.Comment, 0, len(in))
	for _, c := range in {
		body := c.Body
		if c.Page > 0 {
			body = fmt.Sprintf("[Trang %d] %s", c.Page, body)
		}
		cm := comments.Comment{Name: comments.DropUndrawable(c.Name), Body: comments.DropUndrawable(body)}
		for _, r := range c.Replies {
			cm.Replies = append(cm.Replies, comments.Comment{
				Name:    comments.DropUndrawable(r.Name),
				ReplyTo: comments.DropUndrawable(r.To),
				Body:    comments.DropUndrawable(r.Body),
			})
		}
		out = append(out, cm)
	}
	return out, nil
}
