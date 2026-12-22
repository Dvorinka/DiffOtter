package cli

import "github.com/Dvorinka/DiffOtter/internal/review"

func renderReviewText(r review.Result) string {
	return review.RenderText(r)
}

func renderReviewMarkdown(r review.Result) string {
	return review.RenderMarkdown(r)
}

func cleanText(s string) string {
	return review.CleanText(s)
}
