package evaluators

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/network/httputil"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	e2e "github.com/OffchainLabs/prysm/v7/testing/endtoend/params"
	"github.com/OffchainLabs/prysm/v7/testing/endtoend/policies"
	e2etypes "github.com/OffchainLabs/prysm/v7/testing/endtoend/types"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"google.golang.org/grpc"
)

var forkDeadline = 1 * time.Minute

// GloasForkTransition ensures that the gloas hard fork has occurred successfully
var GloasForkTransition = e2etypes.Evaluator{
	Name: "gloas_fork_transition_%d",
	Policy: func(e primitives.Epoch) bool {
		return policies.OnEpoch(params.BeaconConfig().GloasForkEpoch)(e)
	},
	Evaluation: gloasForkOccurs,
}

func gloasForkOccurs(_ *e2etypes.EvaluationContext, _ ...*grpc.ClientConn) error {
	return forkOccurs(params.BeaconConfig().GloasForkEpoch, version.Gloas)
}

// forkOccurs polls the head block over the beacon API until the head reaches the fork's first
// slot, then asserts the block is of the expected fork version.
func forkOccurs(forkEpoch primitives.Epoch, expectedFork int) error {
	forkSlot, err := slots.EpochStart(forkEpoch)
	if err != nil {
		return err
	}
	wantVersion := version.String(expectedFork)
	url := fmt.Sprintf("http://localhost:%d/eth/v2/beacon/blocks/head", e2e.TestParams.Ports.PrysmBeaconNodeHTTPPort)

	ctx, cancel := context.WithTimeout(context.Background(), forkDeadline)
	defer cancel()
	ticker := time.NewTicker(params.BeaconConfig().SlotDuration())
	defer ticker.Stop()

	for {
		gotVersion, slot, err := headBlockVersionAndSlot(ctx, url)
		if err != nil {
			return err
		}
		if slot >= forkSlot {
			if gotVersion != wantVersion {
				return fmt.Errorf("wanted a %s block at slot %d but received %s", wantVersion, slot, gotVersion)
			}
			return nil
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			return fmt.Errorf("timed out waiting for a %s block at slot >= %d, head is at slot %d", wantVersion, forkSlot, slot)
		}
	}
}

// headBlockVersionAndSlot returns the fork version name and slot of the head block. Only the slot
// is decoded from the block itself, which is a string field in every fork's schema.
func headBlockVersionAndSlot(ctx context.Context, url string) (string, primitives.Slot, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", 0, err
	}
	httpResp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", 0, err
	}
	defer func() { _ = httpResp.Body.Close() }()

	if httpResp.StatusCode != http.StatusOK {
		e := httputil.DefaultJsonError{}
		if err = json.NewDecoder(httpResp.Body).Decode(&e); err != nil {
			return "", 0, err
		}
		return "", 0, fmt.Errorf("%s (status code %d)", e.Message, e.Code)
	}

	// Minimal decoding of the head block response to get the slot and version.
	resp := struct {
		Version string `json:"version"`
		Data    struct {
			Message struct {
				Slot string `json:"slot"`
			} `json:"message"`
		} `json:"data"`
	}{}
	if err = json.NewDecoder(httpResp.Body).Decode(&resp); err != nil {
		return "", 0, err
	}

	slot, err := strconv.ParseUint(resp.Data.Message.Slot, 10, 64)
	if err != nil {
		return "", 0, fmt.Errorf("could not parse head block slot %q: %w", resp.Data.Message.Slot, err)
	}

	return resp.Version, primitives.Slot(slot), nil
}
