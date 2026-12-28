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
		// The operator gets an email from the portal. The check itself succeeded.
		status, outcome = "customer-retention/v1 action", nil
	default:
		outcome = runtimeapp.ErrCustomerRetention
	}
	if err := writeJobStatus(path, status); err != nil && !errors.Is(err, os.ErrNotExist) {
		return runtimeapp.ErrCustomerRetention
	}
	return outcome
}

var errJobStatus = errors.New("job status unavailable")

// writeJobStatus writes only into the empty file that Kubernetes provides for a job's
// status. It returns os.ErrNotExist when there is none.
func writeJobStatus(path, status string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return os.ErrNotExist
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() != 0 {
		return errJobStatus
	}
	f, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return errJobStatus
	}
	current, err := f.Stat()
	if err != nil || !os.SameFile(info, current) || current.Size() != 0 {
		_ = f.Close()
		return errJobStatus
	}
	n, err := f.WriteString(status)
	if f.Close() != nil || err != nil || n != len(status) {
		return errJobStatus
	}
	return nil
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
