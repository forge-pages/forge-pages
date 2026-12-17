package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
)

// Deploy uploads a site: a multipart body with the deploy metadata, then the gzip-compressed
// tar that writeArchive streams. If the server has to wait for TLS, progress receives every step it
// reports; nil ignores them. There is no overall timeout, because sites can be large and the server
// limits its wait. ctx still cancels the deploy.
func (c *Client) Deploy(ctx context.Context, meta apitypes.DeployRequest, writeArchive func(io.Writer) error, progress func(apitypes.DeployProgress)) (apitypes.DeployResult, error) {
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		err := func() error {
			mh := textproto.MIMEHeader{}
			mh.Set("Content-Disposition", `form-data; name="meta"`)
			mh.Set("Content-Type", "application/json")
			w, err := mw.CreatePart(mh)
			if err != nil {
				return err
			}
			if err := json.NewEncoder(w).Encode(meta); err != nil {
				return err
			}
			ah := textproto.MIMEHeader{}
			ah.Set("Content-Disposition", `form-data; name="archive"; filename="site.tar.gz"`)
			ah.Set("Content-Type", "application/gzip")
			if w, err = mw.CreatePart(ah); err != nil {
				return err
			}
			if err := writeArchive(w); err != nil {
				return err
			}
			return mw.Close()
		}()
		_ = pw.CloseWithError(err)
	}()
	var res apitypes.DeployResult
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.server+apitypes.DeploymentsPath, pr)
	if err != nil {
		_ = pr.CloseWithError(err) // stops the writer
		return res, err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	// Servers that don't stream ignore the first type and answer with JSON.
	req.Header.Set("Accept", apitypes.DeployStreamType+", application/json")
	resp, err := c.roundTrip(c.httpClient(0), req)
	if err != nil {
		return res, err
	}
	defer resp.Body.Close()
	if t, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type")); t == apitypes.DeployStreamType && resp.StatusCode < 400 {
		return readDeployStream(resp.Body, progress)
	}
	err = c.decode(req, resp, &res)
	return res, err
}

// readDeployStream reads progress until the result or the error on the last line.
func readDeployStream(r io.Reader, progress func(apitypes.DeployProgress)) (apitypes.DeployResult, error) {
	dec := json.NewDecoder(io.LimitReader(r, maxResponse))
	for {
		var e apitypes.DeployEvent
		if err := dec.Decode(&e); err != nil {
			return apitypes.DeployResult{}, interrupted(err)
		}
		switch {
		case e.Error != nil:
			return apitypes.DeployResult{}, e.Error
		case e.Result != nil:
			return *e.Result, nil
		case e.Progress != nil && progress != nil:
			progress(*e.Progress)
		}
	}
}

func interrupted(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if errors.Is(err, io.EOF) {
		err = io.ErrUnexpectedEOF
	}
	return apierr.New("deploy_interrupted", "the server's response ended before the deploy finished: %v", err).
		WithHint("The site may not be published. Run the deploy again.")
}
