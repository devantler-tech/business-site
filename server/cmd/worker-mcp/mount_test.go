package main

import (
	"flag"
	"testing"
)

func TestWorkerDefaultsToDedicatedPortalHost(t *testing.T) {
	flags := flag.NewFlagSet("worker-mcp", flag.ContinueOnError)
	options := workerOptions(flags)
	if !options.AtRoot {
		t.Fatal("default API path must start at /operator")
	}
	if err := flags.Parse([]string{"-at-root=false"}); err != nil || options.AtRoot {
		t.Fatal("the shared host must retain /portal/operator")
	}
}
