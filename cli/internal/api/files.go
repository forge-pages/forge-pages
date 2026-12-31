package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/forge-pages/forge-pages/libs/apierr"
	"github.com/forge-pages/forge-pages/libs/apitypes"
	"github.com/forge-pages/forge-pages/libs/wire"
)

// DeploymentFiles lists one folder of a deployment (repo writers); folder "" is its root.
func (c *Client) DeploymentFiles(ctx context.Context, ref string, id int64, folder string, opts ListOptions) (List[apitypes.DeploymentFile], error) {
	params := &wire.ListDeploymentFilesParams{}
	if folder != "" {
		params.Path = &folder
	}
	request, buildErr := wire.NewListDeploymentFilesRequest(c.base(), ref, id, params)
	l, err := collect[apitypes.DeploymentFile](ctx, c, opts, request, buildErr)
	return l, c.withoutFiles(err)
}

// DeploymentFile opens one file of a deployment (repo writers). The caller closes it. There is no size
// limit and no overall timeout, because a site's files can be large. ctx still cancels the download.
// Reading fails if the file ends early.
func (c *Client) DeploymentFile(ctx context.Context, ref string, id int64, file string) (io.ReadCloser, error) {
	req, err := wire.NewGetDeploymentFileRequest(c.base(), ref, id, &wire.GetDeploymentFileParams{Path: file})
	if err != nil {
		return nil, err
	}
	req = req.WithContext(ctx)
	// A compressed response would lose the length that tells a complete file from a truncated one.
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := c.roundTrip(c.httpClient(0), req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		if err := c.decode(req, resp, nil); err != nil {
			return nil, c.withoutFiles(err)
		}
		return nil, fmt.Errorf("unexpected response from %s: HTTP %d", c.server, resp.StatusCode)
	}
	return fileBody{resp.Body}, nil
}

// withoutFiles explains the error of a server from before it could show a deployment's files.
func (c *Client) withoutFiles(err error) error {
	if e, ok := apierr.As(err); ok && e.Status == http.StatusNotFound && e.Code == "not_found" {
		return apierr.New("server_too_old", "%s can't show the files of a deployment yet", c.server).
			WithHint("Ask its operator to update forge-pages.")
	}
	return err
}

// fileBody says what a failed read means.
type fileBody struct{ io.ReadCloser }

func (b fileBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, context.Canceled) {
		err = fmt.Errorf("the download was interrupted: %w", err)
	}
	return n, err
}
