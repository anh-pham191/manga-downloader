package mcp

import (
	"errors"
	"fmt"

	"github.com/anhpham/downloader/internal/fetcher"
	"github.com/anhpham/downloader/internal/pageformat"
	"github.com/anhpham/downloader/internal/pdfpages"
	"github.com/anhpham/downloader/internal/pipeline"
)

// Error codes surfaced through MCP. Clients (Claude) key on these.
const (
	CodeCFTokenExpired = "CF_TOKEN_EXPIRED"
	CodeRunInProgress  = "RUN_IN_PROGRESS"
	CodeNoArchive      = "NO_ARCHIVE"
	CodeBadInput       = "BAD_INPUT"
	CodeInternal       = "INTERNAL"
	CodeDomainMoved    = "DOMAIN_MOVED"
	CodeEncoderMissing = "ENCODER_MISSING"
	CodeToolsMissing   = "TOOLS_MISSING"
	// CodeSiteRefused is a 403 from a site the cf_clearance cookie is
	// not for (fetcher.ErrSiteRefused). Asking for a new cookie cannot
	// fix it, so it is never CF_TOKEN_EXPIRED.
	CodeSiteRefused = "SITE_REFUSED"
)

// ToolError is a structured error returned from any tool handler.
// The MCP SDK surfaces the Message; Code lives in the data block so
// Claude can branch on it.
type ToolError struct {
	Code    string
	Message string
	Cause   error
}

func (e *ToolError) Error() string {
	if e.Cause != nil {
		return fmt.Sprintf("%s: %s: %v", e.Code, e.Message, e.Cause)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func (e *ToolError) Unwrap() error { return e.Cause }

// MapError converts an internal error into a ToolError with the
// right code. nil passes through.
func MapError(err error) *ToolError {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, fetcher.ErrCloudflareExpired):
		return &ToolError{
			Code:    CodeCFTokenExpired,
			Message: "cf_clearance is invalid or expired. Ask the user for a fresh value (DevTools → Application → Cookies → cf_clearance), then call update_cookie before retrying this tool.",
			Cause:   err,
		}
	case errors.Is(err, fetcher.ErrSiteRefused):
		return &ToolError{
			Code:    CodeSiteRefused,
			Message: "the site refused the request (HTTP 403). This is not the source site's cookie, so update_cookie will not help; tell the user the site is blocking the download and to check the URL in a browser or retry later.",
			Cause:   err,
		}
	case errors.Is(err, pipeline.ErrAnotherInstance):
		return &ToolError{
			Code:    CodeRunInProgress,
			Message: "another sync is in progress against this archive",
			Cause:   err,
		}
	case errors.Is(err, pipeline.ErrNoArchive):
		return &ToolError{
			Code:    CodeNoArchive,
			Message: "no archive found for this manga; use sync_manga to create one",
			Cause:   err,
		}
	case errors.Is(err, pipeline.ErrDomainMoved):
		return &ToolError{
			Code:    CodeDomainMoved,
			Message: "source host unreachable and no `domain` given; ask the user for the new host and call update_all again with `domain`",
			Cause:   err,
		}
	case errors.Is(err, pageformat.ErrEncoderMissing):
		return &ToolError{
			Code:    CodeEncoderMissing,
			Message: "the AVIF encoder (avifenc) is not installed; ask the user to run `brew install libavif`, then retry",
			Cause:   err,
		}
	case errors.Is(err, pdfpages.ErrToolsMissing):
		return &ToolError{
			Code:    CodeToolsMissing,
			Message: "the PDF tools (poppler) are not installed; ask the user to run `brew install poppler`, then retry",
			Cause:   err,
		}
	default:
		return &ToolError{Code: CodeInternal, Message: err.Error(), Cause: err}
	}
}
