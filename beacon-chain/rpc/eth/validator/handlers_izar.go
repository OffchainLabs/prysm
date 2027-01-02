package validator

import (
	"context"
	"io"
	"net/http"

	"github.com/OffchainLabs/prysm/v7/api/server"
	"github.com/OffchainLabs/prysm/v7/api/server/structs"
	"github.com/OffchainLabs/prysm/v7/network/httputil"
	ethpbalpha "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/pkg/errors"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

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
