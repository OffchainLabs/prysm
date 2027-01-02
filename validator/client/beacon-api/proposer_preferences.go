package beacon_api

import (
	"context"
	"encoding/json"
	stderrors "errors"
	"maps"
	"slices"

	"github.com/OffchainLabs/prysm/v7/api"
	"github.com/OffchainLabs/prysm/v7/api/server/structs"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/pkg/errors"
)

const proposerPreferencesEndpoint = "/eth/v1/validator/proposer_preferences"

func (c *beaconApiValidatorClient) submitSignedProposerPreferences(ctx context.Context, prefs []*ethpb.SignedProposerPreferences) error {
	for i, p := range prefs {
		if p == nil || p.Message == nil {
			return errors.Errorf("signed proposer preferences at index %d is nil", i)
		}
	}

	slot := func(p *ethpb.SignedProposerPreferences) primitives.Slot { return p.Message.ProposalSlot }
	return postByFork(prefs, slot, func(headers map[string]string, prefs []*ethpb.SignedProposerPreferences) error {
		return c.handler.PostSSZWithFallback(
			ctx,
			proposerPreferencesEndpoint,
			headers,
			func() ([]byte, error) { return marshalSignedProposerPreferencesSSZ(prefs) },
			func() ([]byte, error) { return marshalSignedProposerPreferencesJSON(prefs) },
		)
	})
}

func postByFork[T any](items []T, slot func(T) primitives.Slot, post func(headers map[string]string, items []T) error) error {
	byVersion := make(map[int][]T)
	for _, item := range items {
		v := max(version.Gloas, slots.ToForkVersion(slot(item)))
		byVersion[v] = append(byVersion[v], item)
	}
	var errs []error
	for _, v := range slices.Sorted(maps.Keys(byVersion)) {
		errs = append(errs, post(map[string]string{api.VersionHeader: version.String(v)}, byVersion[v]))
	}
	return stderrors.Join(errs...)
}

// marshalSignedProposerPreferencesSSZ encodes prefs as the SSZ List[SignedProposerPreferences],
// a concatenation of the fixed-size elements.
func marshalSignedProposerPreferencesSSZ(prefs []*ethpb.SignedProposerPreferences) ([]byte, error) {
	var body []byte
	for _, p := range prefs {
		b, err := p.MarshalSSZ()
		if err != nil {
			return nil, errors.Wrap(err, "failed to marshal signed proposer preferences ssz")
		}
		body = append(body, b...)
	}
	return body, nil
}

func marshalSignedProposerPreferencesJSON(prefs []*ethpb.SignedProposerPreferences) ([]byte, error) {
	jsonPrefs := make([]*structs.SignedProposerPreferences, len(prefs))
	for i, p := range prefs {
		jsonPrefs[i] = structs.SignedProposerPreferencesFromConsensus(p)
	}
	body, err := json.Marshal(jsonPrefs)
	if err != nil {
		return nil, errors.Wrap(err, "failed to marshal signed proposer preferences")
	}
	return body, nil
}
