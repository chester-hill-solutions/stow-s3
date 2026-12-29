package conformance_test

import (
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/chester-hill-solutions/stow-s3/conformance/internal/listingwalk"
)

func TestMultipartPagedReopen(t *testing.T) {
	for _, profile := range []string{"filesystem", "runtimefs", "workspace"} {
		t.Run(profile, func(t *testing.T) {
			host := newResumeHost(t, profile)
			client := host.client()
			if profile != "workspace" {
				createBucket(t.Context(), t, client, "workspace")
			}
			listingwalk.Check(t, client, "workspace", func() *s3.Client { host.restart(); return host.client() })
		})
	}
}
