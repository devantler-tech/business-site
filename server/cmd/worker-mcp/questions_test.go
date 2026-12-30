package main

import (
	"flag"
	"strings"
	"testing"
)

func TestWorkerQuestionsOptIn(t *testing.T) {
	flags := flag.NewFlagSet("worker-mcp", flag.ContinueOnError)
	options := workerOptions(flags)
	if options.Questions || flags.Parse([]string{"-questions"}) != nil || !options.Questions || options.WorkProof {
		t.Fatal("only the questions switch should enable work_ask")
	}
}

func TestWorkerReviewerOptIn(t *testing.T) {
	flags := flag.NewFlagSet("worker-mcp", flag.ContinueOnError)
	options := workerOptions(flags)
	if options.ReviewQuestions || flags.Parse([]string{"-review-questions"}) != nil || !options.ReviewQuestions ||
		options.Questions || options.WorkProof {
		t.Fatal("reviewer must opt in separately")
	}
	for _, option := range []string{"-questions", "-work-proof"} {
		if err := run(t.Context(), []string{"-review-questions", option}, nil); err == nil || !strings.HasPrefix(err.Error(), "usage") {
			t.Fatalf("reviewer combined with %s", option)
		}
	}
}
