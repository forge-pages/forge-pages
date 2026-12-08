package api

import (
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"

	"github.com/forge-pages/forge-pages/libs/apitypes"
)

// Deploy uploads a site: a multipart body with the deploy metadata, then the gzip-compressed
// tar that writeArchive streams. The upload has no overall timeout (sites can be large); ctx
// still cancels it.
func (c *Client) Deploy(ctx context.Context, meta apitypes.DeployRequest, writeArchive func(io.Writer) error) (apitypes.DeployResult, error) {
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
	err = c.send(c.httpClient(0), req, &res)
	return res, err
}
