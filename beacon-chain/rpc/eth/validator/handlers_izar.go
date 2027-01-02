package validator

import (
	"context"
	"fmt"
	"io"
	"net/http"

	"github.com/OffchainLabs/prysm/v7/api/server"
	"github.com/OffchainLabs/prysm/v7/api/server/structs"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/stateutil"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/network/httputil"
	ethpbalpha "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/pkg/errors"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Spec: upgrade_to_izar redraws the proposers, committees and PTC, so a state before it cannot answer for the upgrade epoch.
func izarUpgradeDutiesUnavailable(w http.ResponseWriter, requestedEpoch, currentEpoch primitives.Epoch) bool {
	if requestedEpoch != params.BeaconConfig().IzarForkEpoch || currentEpoch >= requestedEpoch {
		return false
	}
	httputil.HandleError(w, fmt.Sprintf("Duties for the Izar fork epoch %d are not available until the fork", requestedEpoch), http.StatusBadRequest)
	return true
}

// An Izar registry holds the XMSS key behind a zero prefix.
func dutyPubkey(st state.ReadOnlyBeaconState, pubkey [fieldparams.BLSPubkeyLength]byte) string {
	if st.Version() >= version.Izar {
		return hexutil.Encode(pubkey[stateutil.XMSSPubkeyPrefixLength:])
	}
	return hexutil.Encode(pubkey[:])
}

func (s *Server) submitSignedProposerPreferencesIzar(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	var (
		prefs     []*ethpbalpha.SignedProposerPreferencesIzar
		failures  []*server.IndexedError
		decodeErr error
	)
	if httputil.IsRequestSsz(r) {
		prefs, failures, decodeErr = server.DecodeSSZList[ethpbalpha.SignedProposerPreferencesIzar](r.Body)
	} else {
		prefs, failures, decodeErr = server.DecodeJSONList(r.Body, (*structs.SignedProposerPreferences).ToConsensusIzar)
	}
	if decodeErr != nil {
		if errors.Is(decodeErr, io.EOF) {
			httputil.HandleError(w, "No data submitted", http.StatusBadRequest)
		} else {
			httputil.HandleError(w, "Could not decode request body: "+decodeErr.Error(), http.StatusBadRequest)
		}
		return
	}
	if len(failures) > 0 {
		httputil.WriteError(w, &server.IndexedErrorContainer{
			Code:     http.StatusBadRequest,
			Message:  server.ErrIndexedValidationFail,
			Failures: failures,
		})
		return
	}
	if len(prefs) == 0 {
		httputil.HandleError(w, "No data submitted", http.StatusBadRequest)
		return
	}

	if err := s.IzarPreferencesSubmitter.SubmitSignedProposerPreferencesIzar(ctx, prefs); err != nil {
		switch status.Code(err) {
		case codes.InvalidArgument:
			httputil.HandleError(w, status.Convert(err).Message(), http.StatusBadRequest)
		case codes.Unavailable:
			httputil.HandleError(w, status.Convert(err).Message(), http.StatusServiceUnavailable)
		default:
			httputil.HandleError(w, status.Convert(err).Message(), http.StatusInternalServerError)
		}
	}
}
