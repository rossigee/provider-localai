package clients

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"

	"github.com/pkg/errors"
	laiclient "github.com/rossigee/localai-client/client"
)

const (
	// The kinds of branding image a LocalAI instance has.
	BrandingLogo           = "logo"
	BrandingLogoHorizontal = "logo_horizontal"
	BrandingFavicon        = "favicon"

	// MaxBrandingAssetBytes is the largest image LocalAI accepts.
	MaxBrandingAssetBytes = 5 << 20

	brandingAdminPath = "/api/branding/asset/"
	brandingServePath = "/branding/asset/"
)

// GetBrandingFile returns the name of the image an administrator uploaded for
// kind, or "" when there is none. The name is read from the runtime settings
// because LocalAI also serves an add-on's image at the asset address, which is
// not an upload. The settings response carries credentials, so only the three
// file names are decoded.
func GetBrandingFile(ctx context.Context, r *RawClient, kind string) (string, error) {
	var s struct {
		Logo           string `json:"logo_file"`
		LogoHorizontal string `json:"logo_horizontal_file"`
		Favicon        string `json:"favicon_file"`
	}
	if err := r.Do(ctx, http.MethodGet, "/api/settings", nil, &s); err != nil {
		return "", err
	}
	switch kind {
	case BrandingLogo:
		return s.Logo, nil
	case BrandingLogoHorizontal:
		return s.LogoHorizontal, nil
	case BrandingFavicon:
		return s.Favicon, nil
	}
	return "", errors.Errorf("unknown branding asset kind %q", kind)
}

// GetBrandingAsset returns the image LocalAI serves for kind. The error
// satisfies laiclient.IsNotFound when LocalAI has no file to serve.
func GetBrandingAsset(ctx context.Context, r *RawClient, kind string) ([]byte, error) {
	return r.doRaw(ctx, http.MethodGet, brandingServePath+kind, "", nil)
}

// UploadBrandingAsset replaces the image of kind. LocalAI names the stored file
// after the kind and the media type.
func UploadBrandingAsset(ctx context.Context, r *RawClient, kind, filename, mediaType string, data []byte) error {
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", multipart.FileContentDisposition("file", filename))
	h.Set("Content-Type", mediaType)
	part, err := w.CreatePart(h)
	if err != nil {
		return errors.Wrap(err, "cannot encode upload")
	}
	if _, err := part.Write(data); err != nil {
		return errors.Wrap(err, "cannot encode upload")
	}
	if err := w.Close(); err != nil {
		return errors.Wrap(err, "cannot encode upload")
	}
	_, err = r.doRaw(ctx, http.MethodPost, brandingAdminPath+kind, w.FormDataContentType(), &body)
	return err
}

// DeleteBrandingAsset removes the uploaded image of kind, which returns LocalAI
// to its default. It succeeds when there is no upload.
func DeleteBrandingAsset(ctx context.Context, r *RawClient, kind string) error {
	return r.Do(ctx, http.MethodDelete, brandingAdminPath+kind, nil, nil)
}

// doRaw sends a request whose body and response are not JSON.
func (r *RawClient) doRaw(ctx context.Context, method, path, contentType string, body io.Reader) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, r.BaseURL+path, body)
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if r.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+r.APIKey)
	}
	resp, err := r.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	// One byte over the limit is enough to tell a larger file from a match.
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, MaxBrandingAssetBytes+1))
	closeErr := resp.Body.Close()
	if readErr != nil {
		return nil, errors.Wrap(readErr, "cannot read response")
	}
	if closeErr != nil {
		return nil, errors.Wrap(closeErr, "cannot close response body")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &laiclient.APIError{Method: method, Path: path, StatusCode: resp.StatusCode, Body: string(raw)}
	}
	return raw, nil
}
