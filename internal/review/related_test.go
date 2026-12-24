package review

import (
	"strings"
	"testing"
)

func TestValidateRelatedFiles(t *testing.T) {
	base := func() Result {
		r := validResult()
		r.Coverage.RelatedFiles = []RelatedFileRecord{
			{Repository: "octo/lib", Path: "README.md", Status: RelatedFileFetched, Bytes: 12, Digest: "sha256:abc"},
			{Repository: "octo/lib", Path: "missing.md", Status: RelatedFileSkipped, Reason: "not_found"},
		}
		return r
	}
	if err := Validate(base()); err != nil {
		t.Fatalf("Validate() error = %v, want nil", err)
	}

	cases := []struct {
		name   string
		mutate func(*Result)
		want   string
	}{
		{"missing repository", func(r *Result) { r.Coverage.RelatedFiles[0].Repository = "" }, "repository is required"},
		{"missing path", func(r *Result) { r.Coverage.RelatedFiles[0].Path = "" }, "path is required"},
		{"bad status", func(r *Result) { r.Coverage.RelatedFiles[0].Status = "unknown" }, "is not supported"},
		{"fetched without digest", func(r *Result) { r.Coverage.RelatedFiles[0].Digest = "" }, "digest is required"},
		{"negative bytes", func(r *Result) { r.Coverage.RelatedFiles[0].Bytes = -1 }, "must not be negative"},
		{"skipped without reason", func(r *Result) { r.Coverage.RelatedFiles[1].Reason = "" }, "reason is required"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := base()
			tc.mutate(&r)
			err := Validate(r)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Validate() error = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestRelatedFilesRideAlongInJSON(t *testing.T) {
	r := validResult()
	r.Coverage.RelatedFiles = []RelatedFileRecord{
		{Repository: "octo/lib", Path: "README.md", Status: RelatedFileFetched, Bytes: 12, Digest: "sha256:abc"},
	}
	var buf strings.Builder
	if err := EncodeJSON(&buf, r); err != nil {
		t.Fatalf("EncodeJSON() error = %v", err)
	}
	if !strings.Contains(buf.String(), `"relatedFiles"`) || !strings.Contains(buf.String(), `"repository": "octo/lib"`) {
		t.Fatalf("encoded result missing relatedFiles:\n%s", buf.String())
	}
}
