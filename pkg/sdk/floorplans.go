package sdk

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"iter"
	"mime/multipart"
	"net/http"
	"path"
	"strings"

	"github.com/weaveplatform/spaceweave/pkg/client/api"
)

// Floorplans walks every floorplan from params' cursor, a page of
// params' limit at a time.
func (c *Client) Floorplans(ctx context.Context, params *api.ListFloorplansParams) iter.Seq2[api.Floorplan, error] {
	var query api.ListFloorplansParams
	if params != nil {
		query = *params
	}
	return Pages(ctx, query.Cursor, func(ctx context.Context, cursor *string) ([]api.Floorplan, *string, error) {
		page := query
		page.Cursor = cursor
		r, err := c.API.ListFloorplansWithResponse(ctx, &page)
		if err != nil {
			return nil, nil, fmt.Errorf("list floorplans: %w", err)
		}
		if err := Check(r.HTTPResponse, r.Body); err != nil {
			return nil, nil, err
		}
		if r.JSON200 == nil {
			return nil, nil, fmt.Errorf("list floorplans: %w", ErrNoResponse)
		}
		return r.JSON200.Plans, r.JSON200.NextCursor, nil
	})
}

// UploadFloorplan streams a drawing or image to the server, which converts
// and traces it. The plan is in the reply; Duplicate says the same file
// was already there.
func (c *Client) UploadFloorplan(ctx context.Context, name string, source io.Reader) (*api.UploadReply, error) {
	contentType, body, err := multipartBody("image", name, "", source)
	if err != nil {
		return nil, err
	}
	r, err := c.API.UploadFloorplanWithBodyWithResponse(ctx, nil, contentType, body)
	if err != nil {
		return nil, fmt.Errorf("upload floorplan: %w", err)
	}
	return uploaded(r.HTTPResponse, r.Body, r.JSON201, r.JSON200)
}

// AttachFile streams a space plan or reference drawing to a floorplan.
func (c *Client) AttachFile(
	ctx context.Context, id, name string, role api.AttachFloorplanFileMultipartBodyRole, source io.Reader,
) (*api.UploadReply, error) {
	if !role.Valid() {
		return nil, fmt.Errorf("%w: attachment role %q", ErrInput, role)
	}
	contentType, body, err := multipartBody("file", name, string(role), source)
	if err != nil {
		return nil, err
	}
	r, err := c.API.AttachFloorplanFileWithBodyWithResponse(ctx, id, nil, contentType, body)
	if err != nil {
		return nil, fmt.Errorf("attach floorplan file: %w", err)
	}
	return uploaded(r.HTTPResponse, r.Body, r.JSON201, r.JSON200)
}

// uploaded is the reply to an upload: 201 for a new file, 200 for one the
// server already had.
func uploaded(resp *http.Response, body []byte, created, existing *api.UploadReply) (*api.UploadReply, error) {
	if err := Check(resp, body); err != nil {
		return nil, err
	}
	if created != nil {
		return created, nil
	}
	if existing != nil {
		return existing, nil
	}
	return nil, fmt.Errorf("upload: %w", ErrNoResponse)
}

// multipartBody streams file bytes without buffering the drawing or starting
// a goroutine that could remain blocked if a server refuses the upload early.
func multipartBody(field, name, role string, source io.Reader) (string, io.Reader, error) {
	name = path.Base(strings.ReplaceAll(name, "\\", "/"))
	if source == nil || name == "." || name == "/" || name == "" ||
		strings.ContainsAny(name, "\r\n") {
		return "", nil, fmt.Errorf("%w: supply a file name and reader", ErrInput)
	}
	var buffer bytes.Buffer
	writer := multipart.NewWriter(&buffer)
	if role != "" {
		if err := writer.WriteField("role", role); err != nil {
			return "", nil, fmt.Errorf("multipart role: %w", err)
		}
	}
	if _, err := writer.CreateFormFile(field, name); err != nil {
		return "", nil, fmt.Errorf("multipart file: %w", err)
	}
	header := bytes.Clone(buffer.Bytes())
	buffer.Reset()
	if err := writer.Close(); err != nil {
		return "", nil, fmt.Errorf("multipart boundary: %w", err)
	}
	return writer.FormDataContentType(), io.MultiReader(
		bytes.NewReader(header),
		source,
		bytes.NewReader(buffer.Bytes()),
	), nil
}
