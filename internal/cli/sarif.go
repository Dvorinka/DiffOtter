package cli

import "github.com/Dvorinka/DiffOtter/internal/review"

const sarifSchemaURL = review.SARIFSchemaURL

type sarifLog = review.SARIFLog

func renderSARIF(r review.Result) ([]byte, error) {
	return review.RenderSARIF(r, Version)
}
