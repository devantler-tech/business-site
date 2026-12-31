package main

import (
	"flag"
	"strings"
	"testing"
)

func TestWorkerSuggestionsNeedProofAndSeparateOptIn(t *testing.T) {
	flags := flag.NewFlagSet("worker-mcp", flag.ContinueOnError)
	options := workerOptions(flags)
	if options.Suggestions || flags.Parse([]string{"-work-proof"}) != nil || options.Suggestions {
		t.Fatal("delivery proof must not enable suggestions")
	}
	if flags.Parse([]string{"-suggestions"}) != nil || !options.Suggestions || !options.WorkProof || options.Questions || options.ReviewQuestions {
		t.Fatal("suggestions changed unrelated options")
	}
	for _, args := range [][]string{{"-suggestions"}, {"-work-proof", "-suggestions", "-review-questions"}} {
		if err := run(t.Context(), args, nil); err == nil || !strings.HasPrefix(err.Error(), "usage") {
			t.Fatalf("accepted invalid combination %v", args)
		}
	}
}
