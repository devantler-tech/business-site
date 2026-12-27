package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"syscall"

	"github.com/devantler-tech/business-site/server/internal/identity"
	"github.com/devantler-tech/business-site/server/internal/runtimeapp"
)

const retentionCheckOption = "check-customer-retention-projection"

var errRetentionAction = errors.New("customer retention action due")

// Only an existing empty termination file may receive the fixed status.
// The observer must also verify the Job identity and matching exit code.
func finishRetentionCheck(path string, outcome error) error {
	status := "customer-retention/v1 incomplete"
	switch outcome {
	case nil:
		status = "customer-retention/v1 clear"
	case errRetentionAction:
		status = "customer-retention/v1 action"
	default:
		outcome = runtimeapp.ErrCustomerRetention
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return outcome
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() != 0 {
		return runtimeapp.ErrCustomerRetention
	}
	f, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return runtimeapp.ErrCustomerRetention
	}
	current, err := f.Stat()
	if err != nil || !os.SameFile(info, current) || current.Size() != 0 {
		_ = f.Close()
		return runtimeapp.ErrCustomerRetention
	}
	n, err := f.WriteString(status)
	if f.Close() != nil || err != nil || n != len(status) {
		return runtimeapp.ErrCustomerRetention
	}
	return outcome
}

func writeRetentionCheck(output io.Writer, report identity.CustomerRetention, err error) error {
	if err != nil || json.NewEncoder(output).Encode(report) != nil {
		return runtimeapp.ErrCustomerRetention
	}
	if report.NeedsAction() {
		return errRetentionAction
	}
	return nil
}
