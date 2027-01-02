package lineage

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/ashish10alex/xf/internal/gcpauth"
)

type failing struct{ err error }

func (f failing) RoundTrip(*http.Request) (*http.Response, error) { return nil, f.err }

// What is wrong with the credentials is said, without the request.
func TestPostSaysWhyCredentialsFail(t *testing.T) {
	c := &Client{http: &http.Client{Transport: failing{fmt.Errorf("%w: key file has no private key", gcpauth.ErrNoCredentials)}}}
	_, err := c.post(context.Background(), "https://lineage.invalid/v1", nil, "projects/p/locations/eu")
	if !errors.Is(err, ErrAuth) || !strings.Contains(err.Error(), "no private key") || strings.Contains(err.Error(), "lineage.invalid") {
		t.Errorf("err = %v", err)
	}
}
