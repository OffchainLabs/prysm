package sync

import (
	"bytes"
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/OffchainLabs/go-bitfield"
	mock "github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/cache"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	dbtest "github.com/OffchainLabs/prysm/v7/beacon-chain/db/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/operations/attestations"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p"
	p2ptest "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/startup"
	mockSync "github.com/OffchainLabs/prysm/v7/beacon-chain/sync/initial-sync/testing"
	lruwrpr "github.com/OffchainLabs/prysm/v7/cache/lru"
	"github.com/OffchainLabs/prysm/v7/config/features"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/crypto/bls"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1/attestation"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
	pubsubpb "github.com/libp2p/go-libp2p-pubsub/pb"
	"github.com/libp2p/go-libp2p/core/peer"
)

func TestVerifyIndexInCommittee_CanVerify(t *testing.T) {
	ctx := t.Context()
	params.SetupTestConfigCleanup(t)
	params.OverrideBeaconConfig(params.MinimalSpecConfig())

	service := &Service{}
	validators := uint64(32)
	s, _ := util.DeterministicGenesisState(t, validators)
	require.NoError(t, s.SetSlot(params.BeaconConfig().SlotsPerEpoch))

	bf := bitfield.NewBitlist(validators / uint64(params.BeaconConfig().SlotsPerEpoch))
	bf.SetBitAt(0, true)
	att := &ethpb.Attestation{Data: &ethpb.AttestationData{}, AggregationBits: bf}

	committee, err := helpers.BeaconCommitteeFromState(t.Context(), s, att.Data.Slot, att.Data.CommitteeIndex)
	assert.NoError(t, err)
	indices, err := attestation.AttestingIndices(att, committee)
	require.NoError(t, err)

	result, err := service.validateIndexInCommittee(ctx, att, primitives.ValidatorIndex(indices[0]), committee)
	require.NoError(t, err)
	assert.Equal(t, pubsub.ValidationAccept, result)

	wanted := "validator index 1000 is not within the committee"
	result, err = service.validateIndexInCommittee(ctx, att, 1000, committee)
	assert.ErrorContains(t, wanted, err)
	assert.Equal(t, pubsub.ValidationReject, result)
}

func TestVerifyIndexInCommittee_ExistsInBeaconCommittee(t *testing.T) {
	ctx := t.Context()
	params.SetupTestConfigCleanup(t)
	params.OverrideBeaconConfig(params.MinimalSpecConfig())

	validators := uint64(64)
	s, _ := util.DeterministicGenesisState(t, validators)
	require.NoError(t, s.SetSlot(params.BeaconConfig().SlotsPerEpoch))

	att := &ethpb.Attestation{Data: &ethpb.AttestationData{}}

	committee, err := helpers.BeaconCommitteeFromState(t.Context(), s, att.Data.Slot, att.Data.CommitteeIndex)
	require.NoError(t, err)

	bl := bitfield.NewBitlist(uint64(len(committee)))
	att.AggregationBits = bl

	service := &Service{}
	result, err := service.validateIndexInCommittee(ctx, att, committee[0], committee)
	require.ErrorContains(t, "no attesting indices", err)
	assert.Equal(t, pubsub.ValidationReject, result)

	att.AggregationBits.SetBitAt(0, true)

	result, err = service.validateIndexInCommittee(ctx, att, committee[0], committee)
	require.NoError(t, err)
	assert.Equal(t, pubsub.ValidationAccept, result)

	wanted := "validator index 1000 is not within the committee"
	result, err = service.validateIndexInCommittee(ctx, att, 1000, committee)
	assert.ErrorContains(t, wanted, err)
	assert.Equal(t, pubsub.ValidationReject, result)

	// Test the edge case where committee index equals count (should be rejected)
	// With 64 validators and minimal config, count = 2, so valid indices are 0 and 1
	att.Data.CommitteeIndex = 2
	_, _, result, err = service.validateCommitteeIndexAndCount(ctx, att, s)
	require.ErrorContains(t, "committee index 2 >= 2", err)
	assert.Equal(t, pubsub.ValidationReject, result)
}

func TestVerifyIndexInCommittee_ExistsInBeaconCommittee_Electra(t *testing.T) {
	ctx := t.Context()
	params.SetupTestConfigCleanup(t)
	params.OverrideBeaconConfig(params.MinimalSpecConfig())

	validators := uint64(64)
	s, _ := util.DeterministicGenesisState(t, validators)
	require.NoError(t, s.SetSlot(params.BeaconConfig().SlotsPerEpoch))

	att := &ethpb.AttestationElectra{Data: &ethpb.AttestationData{}}

	committee, err := helpers.BeaconCommitteeFromState(t.Context(), s, att.Data.Slot, att.Data.CommitteeIndex)
	require.NoError(t, err)

	bl := bitfield.NewBitlist(uint64(len(committee)))
	att.AggregationBits = bl
	att.CommitteeBits = primitives.NewAttestationCommitteeBits()

	service := &Service{}

	att.Data.CommitteeIndex = 1
	_, _, result, err := service.validateCommitteeIndexAndCount(ctx, att, s)
	require.ErrorContains(t, "attestation data's committee index must be 0", err)
	assert.Equal(t, pubsub.ValidationReject, result)

	att.Data.CommitteeIndex = 0
	_, _, result, err = service.validateCommitteeIndexAndCount(ctx, att, s)
	require.ErrorContains(t, "committee bits have no bit set", err)
	assert.Equal(t, pubsub.ValidationReject, result)

	att.CommitteeBits.SetBitAt(0, true)
	att.CommitteeBits.SetBitAt(1, true)

	_, _, result, err = service.validateCommitteeIndexAndCount(ctx, att, s)
	require.ErrorContains(t, "expected 1 committee bit indice got 2", err)
	assert.Equal(t, pubsub.ValidationReject, result)

	// Unset committee index 0
	att.CommitteeBits.SetBitAt(0, false)
	ci, _, result, err := service.validateCommitteeIndexAndCount(ctx, att, s)
	require.NoError(t, err)
	assert.Equal(t, pubsub.ValidationAccept, result)
	assert.Equal(t, ci, primitives.CommitteeIndex(1))

	newAtt := &ethpb.SingleAttestation{Data: &ethpb.AttestationData{}, CommitteeId: 1}

	newAtt.Data.CommitteeIndex = 1
	_, _, result, err = service.validateCommitteeIndexAndCount(ctx, newAtt, s)
	require.ErrorContains(t, "attestation data's committee index must be 0", err)
	assert.Equal(t, pubsub.ValidationReject, result)

	newAtt.Data.CommitteeIndex = 0
	ci, _, result, err = service.validateCommitteeIndexAndCount(ctx, newAtt, s)
	require.NoError(t, err)
	assert.Equal(t, pubsub.ValidationAccept, result)
	assert.Equal(t, ci, primitives.CommitteeIndex(1))
}

func TestVerifyIndexInCommittee_Electra(t *testing.T) {
	ctx := t.Context()
	s, _ := util.DeterministicGenesisStateElectra(t, 64)
	service := &Service{}
	cb := primitives.NewAttestationCommitteeBits()
	cb.SetBitAt(0, true)
	att := &ethpb.AttestationElectra{Data: &ethpb.AttestationData{}, CommitteeBits: cb}
	committee, err := helpers.BeaconCommitteeFromState(t.Context(), s, att.Data.Slot, att.Data.CommitteeIndex)
	require.NoError(t, err)
	bl := bitfield.NewBitlist(uint64(len(committee)))
	bl.SetBitAt(0, true)
	att.AggregationBits = bl

	result, err := service.validateIndexInCommittee(ctx, att, committee[0], committee)
	require.NoError(t, err)
	assert.Equal(t, pubsub.ValidationAccept, result)
}

func TestVerifySelection_NotAnAggregator(t *testing.T) {
	ctx := t.Context()
	params.SetupTestConfigCleanup(t)
	params.OverrideBeaconConfig(params.MinimalSpecConfig())
	validators := uint64(2048)
	beaconState, privKeys := util.DeterministicGenesisState(t, validators)

	sig := privKeys[0].Sign([]byte{'A'})
	data := util.HydrateAttestationData(&ethpb.AttestationData{})
	committee, err := helpers.BeaconCommitteeFromState(ctx, beaconState, data.Slot, data.CommitteeIndex)
	require.NoError(t, err)
	_, err = validateSelectionIndex(ctx, beaconState, data.Slot, committee, 0, sig.Marshal())
	wanted := "validator is not an aggregator for slot"
	assert.ErrorContains(t, wanted, err)
}

func TestValidateAggregateAndProof_NoBlock(t *testing.T) {
	db := dbtest.SetupDB(t)
	p := p2ptest.NewTestP2P(t)

	att := util.HydrateAttestation(&ethpb.Attestation{
		Data: &ethpb.AttestationData{
			Source: &ethpb.Checkpoint{Root: bytesutil.PadTo([]byte("hello-world"), 32)},
			Target: &ethpb.Checkpoint{Root: bytesutil.PadTo([]byte("hello-world"), 32)},
		},
	})

	aggregateAndProof := &ethpb.AggregateAttestationAndProof{
		SelectionProof:  bytesutil.PadTo([]byte{'A'}, fieldparams.BLSSignatureLength),
		Aggregate:       att,
		AggregatorIndex: 0,
	}
	signedAggregateAndProof := &ethpb.SignedAggregateAttestationAndProof{Message: aggregateAndProof, Signature: make([]byte, fieldparams.BLSSignatureLength)}

	c := lruwrpr.New(10)
	r := &Service{
		cfg: &config{
			p2p:         p,
			beaconDB:    db,
			initialSync: &mockSync.Sync{IsSyncing: false},
			attPool:     attestations.NewPool(),
			chain:       &mock.ChainService{},
		},
		blkRootToPendingAtts:           make(map[[32]byte][]any),
		seenAggregatedAttestationCache: c,
	}
	r.initCaches()

	buf := new(bytes.Buffer)
	_, err := p.Encoding().EncodeGossip(buf, signedAggregateAndProof)
	require.NoError(t, err)

	topic := p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.SignedAggregateAttestationAndProof]()]
	msg := &pubsub.Message{
		Message: &pubsubpb.Message{
			Data:  buf.Bytes(),
			Topic: &topic,
		},
	}

	if res, err := r.validateAggregateAndProof(t.Context(), "", msg); res == pubsub.ValidationAccept {
		_ = err
		t.Error("Expected validate to fail")
	}
}

func TestValidateAggregateAndProof_NotWithinSlotRange(t *testing.T) {
	db := dbtest.SetupDB(t)
	p := p2ptest.NewTestP2P(t)

	validators := uint64(256)
	beaconState, _ := util.DeterministicGenesisState(t, validators)

	b := util.NewBeaconBlock()
	util.SaveBlock(t, t.Context(), db, b)
	root, err := b.Block.HashTreeRoot()
	require.NoError(t, err)
	s, err := util.NewBeaconState()
	require.NoError(t, err)
	require.NoError(t, db.SaveState(t.Context(), s, root))

	aggBits := bitfield.NewBitlist(3)
	aggBits.SetBitAt(0, true)
	att := &ethpb.Attestation{
		Data: &ethpb.AttestationData{
			Slot:            1,
			BeaconBlockRoot: root[:],
			Source:          &ethpb.Checkpoint{Epoch: 0, Root: bytesutil.PadTo([]byte("hello-world"), 32)},
			Target:          &ethpb.Checkpoint{Epoch: 0, Root: bytesutil.PadTo([]byte("hello-world"), 32)},
		},
		AggregationBits: aggBits,
		Signature:       make([]byte, fieldparams.BLSSignatureLength),
	}

	aggregateAndProof := &ethpb.AggregateAttestationAndProof{
		Aggregate:      att,
		SelectionProof: make([]byte, fieldparams.BLSSignatureLength),
	}
	signedAggregateAndProof := &ethpb.SignedAggregateAttestationAndProof{Message: aggregateAndProof, Signature: make([]byte, fieldparams.BLSSignatureLength)}

	require.NoError(t, beaconState.SetGenesisTime(time.Now()))

	r := &Service{
		cfg: &config{
			p2p:         p,
			beaconDB:    db,
			initialSync: &mockSync.Sync{IsSyncing: false},
			chain: &mock.ChainService{
				Genesis: time.Now(),
				State:   beaconState,
			},
			attPool:             attestations.NewPool(),
			attestationNotifier: (&mock.ChainService{}).OperationNotifier(),
		},
		seenAggregatedAttestationCache: lruwrpr.New(10),
	}
	r.initCaches()

	buf := new(bytes.Buffer)
	_, err = p.Encoding().EncodeGossip(buf, signedAggregateAndProof)
	require.NoError(t, err)

	topic := p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.SignedAggregateAttestationAndProof]()]
	msg := &pubsub.Message{
		Message: &pubsubpb.Message{
			Data:  buf.Bytes(),
			Topic: &topic,
		},
	}

	if res, err := r.validateAggregateAndProof(t.Context(), "", msg); res == pubsub.ValidationAccept {
		_ = err
		t.Error("Expected validate to fail")
	}

	att.Data.Slot = 1<<32 - 1

	buf = new(bytes.Buffer)
	_, err = p.Encoding().EncodeGossip(buf, signedAggregateAndProof)
	require.NoError(t, err)

	msg = &pubsub.Message{
		Message: &pubsubpb.Message{
			Data:  buf.Bytes(),
			Topic: &topic,
		},
	}
	if res, err := r.validateAggregateAndProof(t.Context(), "", msg); res == pubsub.ValidationAccept {
		_ = err
		t.Error("Expected validate to fail")
	}
}

func TestValidateAggregateAndProof_ExistedInPool(t *testing.T) {
	db := dbtest.SetupDB(t)
	p := p2ptest.NewTestP2P(t)

	validators := uint64(256)
	beaconState, _ := util.DeterministicGenesisState(t, validators)

	b := util.NewBeaconBlock()
	util.SaveBlock(t, t.Context(), db, b)
	root, err := b.Block.HashTreeRoot()
	require.NoError(t, err)

	aggBits := bitfield.NewBitlist(3)
	aggBits.SetBitAt(0, true)
	att := &ethpb.Attestation{
		Data: &ethpb.AttestationData{
			Slot:            1,
			BeaconBlockRoot: root[:],
			Source:          &ethpb.Checkpoint{Epoch: 0, Root: bytesutil.PadTo([]byte("hello-world"), 32)},
			Target:          &ethpb.Checkpoint{Epoch: 0, Root: bytesutil.PadTo([]byte("hello-world"), 32)},
		},
		AggregationBits: aggBits,
		Signature:       make([]byte, fieldparams.BLSSignatureLength),
	}

	aggregateAndProof := &ethpb.AggregateAttestationAndProof{
		Aggregate:      att,
		SelectionProof: make([]byte, fieldparams.BLSSignatureLength),
	}
	signedAggregateAndProof := &ethpb.SignedAggregateAttestationAndProof{Message: aggregateAndProof, Signature: make([]byte, fieldparams.BLSSignatureLength)}

	require.NoError(t, beaconState.SetGenesisTime(time.Now()))
	r := &Service{
		cfg: &config{
			attPool:     attestations.NewPool(),
			p2p:         p,
			beaconDB:    db,
			initialSync: &mockSync.Sync{IsSyncing: false},
			chain: &mock.ChainService{Genesis: time.Now(),
				State: beaconState},
			attestationNotifier: (&mock.ChainService{}).OperationNotifier(),
		},
		seenAggregatedAttestationCache: lruwrpr.New(10),
		blkRootToPendingAtts:           make(map[[32]byte][]any),
	}
	r.initCaches()

	buf := new(bytes.Buffer)
	_, err = p.Encoding().EncodeGossip(buf, signedAggregateAndProof)
	require.NoError(t, err)

	topic := p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.SignedAggregateAttestationAndProof]()]
	msg := &pubsub.Message{
		Message: &pubsubpb.Message{
			Data:  buf.Bytes(),
			Topic: &topic,
		},
	}

	require.NoError(t, r.cfg.attPool.SaveBlockAttestation(att))
	if res, err := r.validateAggregateAndProof(t.Context(), "", msg); res == pubsub.ValidationAccept {
		_ = err
		t.Error("Expected validate to fail")
	}
}

func TestValidateAggregateAndProof_CanValidate(t *testing.T) {
	db := dbtest.SetupDB(t)
	p := p2ptest.NewTestP2P(t)

	validators := uint64(256)
	beaconState, privKeys := util.DeterministicGenesisState(t, validators)

	b := util.NewBeaconBlock()
	util.SaveBlock(t, t.Context(), db, b)
	root, err := b.Block.HashTreeRoot()
	require.NoError(t, err)
	s, err := util.NewBeaconState()
	require.NoError(t, err)
	require.NoError(t, db.SaveState(t.Context(), s, root))

	aggBits := bitfield.NewBitlist(validators / uint64(params.BeaconConfig().SlotsPerEpoch))
	aggBits.SetBitAt(0, true)
	att := &ethpb.Attestation{
		Data: &ethpb.AttestationData{
			Slot:            1,
			BeaconBlockRoot: root[:],
			Source:          &ethpb.Checkpoint{Epoch: 0, Root: bytesutil.PadTo([]byte("hello-world"), 32)},
			Target:          &ethpb.Checkpoint{Epoch: 0, Root: root[:]},
		},
		AggregationBits: aggBits,
	}

	committee, err := helpers.BeaconCommitteeFromState(t.Context(), beaconState, att.Data.Slot, att.Data.CommitteeIndex)
	assert.NoError(t, err)
	attestingIndices, err := attestation.AttestingIndices(att, committee)
	require.NoError(t, err)
	assert.NoError(t, err)
	attesterDomain, err := signing.Domain(beaconState.Fork(), 0, params.BeaconConfig().DomainBeaconAttester, beaconState.GenesisValidatorsRoot())
	assert.NoError(t, err)
	hashTreeRoot, err := signing.ComputeSigningRoot(att.Data, attesterDomain)
	assert.NoError(t, err)
	sigs := make([]bls.Signature, len(attestingIndices))
	for i, indice := range attestingIndices {
		sig := privKeys[indice].Sign(hashTreeRoot[:])
		sigs[i] = sig
	}
	att.Signature = bls.AggregateSignatures(sigs).Marshal()
	ai := committee[0]
	sszUint := primitives.SSZUint64(att.Data.Slot)
	sig, err := signing.ComputeDomainAndSign(beaconState, 0, &sszUint, params.BeaconConfig().DomainSelectionProof, privKeys[ai])
	require.NoError(t, err)
	aggregateAndProof := &ethpb.AggregateAttestationAndProof{
		SelectionProof:  sig,
		Aggregate:       att,
		AggregatorIndex: ai,
	}
	signedAggregateAndProof := &ethpb.SignedAggregateAttestationAndProof{Message: aggregateAndProof}
	signedAggregateAndProof.Signature, err = signing.ComputeDomainAndSign(beaconState, 0, signedAggregateAndProof.Message, params.BeaconConfig().DomainAggregateAndProof, privKeys[ai])
	require.NoError(t, err)

	require.NoError(t, beaconState.SetGenesisTime(time.Now()))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	chain := &mock.ChainService{Genesis: time.Now().Add(-oneEpoch()),
		Optimistic:       true,
		DB:               db,
		State:            beaconState,
		ValidAttestation: true,
		FinalizedCheckPoint: &ethpb.Checkpoint{
			Epoch: 0,
			Root:  att.Data.BeaconBlockRoot,
		}}
	r := &Service{
		ctx: ctx,
		cfg: &config{
			p2p:                 p,
			beaconDB:            db,
			initialSync:         &mockSync.Sync{IsSyncing: false},
			chain:               chain,
			clock:               startup.NewClock(chain.Genesis, chain.ValidatorsRoot),
			attPool:             attestations.NewPool(),
			attestationNotifier: (&mock.ChainService{}).OperationNotifier(),
		},
		seenAggregatedAttestationCache: lruwrpr.New(10),
		signatureChan:                  make(chan *signatureVerifier, verifierLimit),
	}
	r.initCaches()
	go r.verifierRoutine()
	// Only the beacon block root and the target root are checked against the bad block cache.
	r.setBadBlock(ctx, bytesutil.ToBytes32(att.Data.Source.Root))

	buf := new(bytes.Buffer)
	_, err = p.Encoding().EncodeGossip(buf, signedAggregateAndProof)
	require.NoError(t, err)

	topic := p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.SignedAggregateAttestationAndProof]()]
	d := r.currentForkDigest()
	topic = r.addDigestToTopic(topic, d)
	msg := &pubsub.Message{
		Message: &pubsubpb.Message{
			Data:  buf.Bytes(),
			Topic: &topic,
		},
	}
	res, err := r.validateAggregateAndProof(t.Context(), "", msg)
	assert.NoError(t, err)
	assert.Equal(t, pubsub.ValidationAccept, res, "Validated status is false")
	assert.NotNil(t, msg.ValidatorData, "Did not set validator data")
}

func TestValidateAggregateAndProof_RejectWrongLengthAfterSeen(t *testing.T) {
	tests := []struct {
		name         string
		experimental bool
		seed         func(t *testing.T, r *Service, att *ethpb.Attestation)
	}{
		{
			name: "aggregated pool",
			seed: func(t *testing.T, r *Service, att *ethpb.Attestation) {
				require.NoError(t, r.cfg.attPool.SaveAggregatedAttestation(att))
			},
		},
		{
			name: "block pool",
			seed: func(t *testing.T, r *Service, att *ethpb.Attestation) {
				require.NoError(t, r.cfg.attPool.SaveBlockAttestation(att))
			},
		},
		{
			name: "seen aggregated pool",
			seed: func(t *testing.T, r *Service, att *ethpb.Attestation) {
				require.NoError(t, r.cfg.attPool.SaveAggregatedAttestation(att))
				require.NoError(t, r.cfg.attPool.DeleteAggregatedAttestation(att))
			},
		},
		{
			name:         "experimental pool",
			experimental: true,
			seed: func(t *testing.T, r *Service, att *ethpb.Attestation) {
				require.NoError(t, r.cfg.attestationCache.Add(att))
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetCfg := features.InitWithReset(&features.Flags{EnableExperimentalAttestationPool: tt.experimental})
			defer resetCfg()

			db := dbtest.SetupDB(t)
			p := p2ptest.NewTestP2P(t)
			beaconState, _ := util.DeterministicGenesisState(t, 256)

			b := util.NewBeaconBlock()
			util.SaveBlock(t, t.Context(), db, b)
			root, err := b.Block.HashTreeRoot()
			require.NoError(t, err)
			s, err := util.NewBeaconState()
			require.NoError(t, err)
			require.NoError(t, db.SaveState(t.Context(), s, root))

			data := &ethpb.AttestationData{
				Slot:            1,
				BeaconBlockRoot: root[:],
				Source:          &ethpb.Checkpoint{Epoch: 0, Root: bytesutil.PadTo([]byte("hello-world"), 32)},
				Target:          &ethpb.Checkpoint{Epoch: 0, Root: root[:]},
			}
			committee, err := helpers.BeaconCommitteeFromState(t.Context(), beaconState, data.Slot, data.CommitteeIndex)
			require.NoError(t, err)

			seenBits := bitfield.NewBitlist(uint64(len(committee)))
			seenBits.SetBitAt(0, true)
			seenBits.SetBitAt(1, true)
			seen := &ethpb.Attestation{
				Data:            data,
				AggregationBits: seenBits,
				Signature:       make([]byte, fieldparams.BLSSignatureLength),
			}

			wrongBits := bitfield.NewBitlist(uint64(len(committee) + 5))
			wrongBits.SetBitAt(0, true)
			signedAggregateAndProof := &ethpb.SignedAggregateAttestationAndProof{
				Message: &ethpb.AggregateAttestationAndProof{
					Aggregate: &ethpb.Attestation{
						Data:            data,
						AggregationBits: wrongBits,
						Signature:       make([]byte, fieldparams.BLSSignatureLength),
					},
					SelectionProof:  make([]byte, fieldparams.BLSSignatureLength),
					AggregatorIndex: committee[1],
				},
				Signature: make([]byte, fieldparams.BLSSignatureLength),
			}

			chain := &mock.ChainService{
				Genesis:             time.Now().Add(-oneEpoch()),
				DB:                  db,
				State:               beaconState,
				FinalizedCheckPoint: &ethpb.Checkpoint{Epoch: 0, Root: root[:]},
			}
			r := &Service{
				ctx: t.Context(),
				cfg: &config{
					p2p:                 p,
					beaconDB:            db,
					initialSync:         &mockSync.Sync{IsSyncing: false},
					chain:               chain,
					clock:               startup.NewClock(chain.Genesis, chain.ValidatorsRoot),
					attPool:             attestations.NewPool(),
					attestationCache:    cache.NewAttestationCache(),
					attestationNotifier: (&mock.ChainService{}).OperationNotifier(),
				},
				seenAggregatedAttestationCache: lruwrpr.New(10),
			}
			r.initCaches()
			tt.seed(t, r, seen)

			buf := new(bytes.Buffer)
			_, err = p.Encoding().EncodeGossip(buf, signedAggregateAndProof)
			require.NoError(t, err)
			topic := p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.SignedAggregateAttestationAndProof]()]
			topic = r.addDigestToTopic(topic, r.currentForkDigest())
			msg := &pubsub.Message{Message: &pubsubpb.Message{Data: buf.Bytes(), Topic: &topic}}

			res, err := r.validateAggregateAndProof(t.Context(), "", msg)
			require.ErrorContains(t, "wanted participants bitfield length", err)
			assert.Equal(t, pubsub.ValidationReject, res)
		})
	}
}

func TestVerifyIndexInCommittee_SeenAggregatorEpoch(t *testing.T) {
	db := dbtest.SetupDB(t)
	p := p2ptest.NewTestP2P(t)

	validators := uint64(256)
	beaconState, privKeys := util.DeterministicGenesisState(t, validators)

	b := util.NewBeaconBlock()
	util.SaveBlock(t, t.Context(), db, b)
	root, err := b.Block.HashTreeRoot()
	require.NoError(t, err)
	s, err := util.NewBeaconState()
	require.NoError(t, err)
	require.NoError(t, db.SaveState(t.Context(), s, root))

	aggBits := bitfield.NewBitlist(validators / uint64(params.BeaconConfig().SlotsPerEpoch))
	aggBits.SetBitAt(0, true)
	att := &ethpb.Attestation{
		Data: &ethpb.AttestationData{
			Slot:            1,
			BeaconBlockRoot: root[:],
			Source:          &ethpb.Checkpoint{Epoch: 0, Root: bytesutil.PadTo([]byte("hello-world"), 32)},
			Target:          &ethpb.Checkpoint{Epoch: 0, Root: root[:]},
		},
		AggregationBits: aggBits,
	}

	committee, err := helpers.BeaconCommitteeFromState(t.Context(), beaconState, att.Data.Slot, att.Data.CommitteeIndex)
	require.NoError(t, err)
	attestingIndices, err := attestation.AttestingIndices(att, committee)
	require.NoError(t, err)
	attesterDomain, err := signing.Domain(beaconState.Fork(), 0, params.BeaconConfig().DomainBeaconAttester, beaconState.GenesisValidatorsRoot())
	require.NoError(t, err)
	hashTreeRoot, err := signing.ComputeSigningRoot(att.Data, attesterDomain)
	assert.NoError(t, err)
	sigs := make([]bls.Signature, len(attestingIndices))
	for i, indice := range attestingIndices {
		sig := privKeys[indice].Sign(hashTreeRoot[:])
		sigs[i] = sig
	}
	att.Signature = bls.AggregateSignatures(sigs).Marshal()
	ai := committee[0]
	sszUint := primitives.SSZUint64(att.Data.Slot)
	sig, err := signing.ComputeDomainAndSign(beaconState, 0, &sszUint, params.BeaconConfig().DomainSelectionProof, privKeys[ai])
	require.NoError(t, err)
	aggregateAndProof := &ethpb.AggregateAttestationAndProof{
		SelectionProof:  sig,
		Aggregate:       att,
		AggregatorIndex: ai,
	}
	signedAggregateAndProof := &ethpb.SignedAggregateAttestationAndProof{Message: aggregateAndProof}
	signedAggregateAndProof.Signature, err = signing.ComputeDomainAndSign(beaconState, 0, signedAggregateAndProof.Message, params.BeaconConfig().DomainAggregateAndProof, privKeys[ai])
	require.NoError(t, err)
	require.NoError(t, beaconState.SetGenesisTime(time.Now()))

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	chain := &mock.ChainService{Genesis: time.Now().Add(-oneEpoch()),
		DB:               db,
		ValidatorsRoot:   [32]byte{'A'},
		State:            beaconState,
		ValidAttestation: true,
		FinalizedCheckPoint: &ethpb.Checkpoint{
			Epoch: 0,
			Root:  signedAggregateAndProof.Message.Aggregate.Data.BeaconBlockRoot,
		}}
	r := &Service{
		ctx: ctx,
		cfg: &config{
			p2p:                 p,
			beaconDB:            db,
			initialSync:         &mockSync.Sync{IsSyncing: false},
			chain:               chain,
			clock:               startup.NewClock(chain.Genesis, chain.ValidatorsRoot),
			attPool:             attestations.NewPool(),
			attestationNotifier: (&mock.ChainService{}).OperationNotifier(),
		},
		seenAggregatedAttestationCache: lruwrpr.New(10),
		signatureChan:                  make(chan *signatureVerifier, verifierLimit),
	}
	r.initCaches()
	go r.verifierRoutine()

	buf := new(bytes.Buffer)
	_, err = p.Encoding().EncodeGossip(buf, signedAggregateAndProof)
	require.NoError(t, err)

	topic := p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.SignedAggregateAttestationAndProof]()]
	d := r.currentForkDigest()
	topic = r.addDigestToTopic(topic, d)
	msg := &pubsub.Message{
		Message: &pubsubpb.Message{
			Data:  buf.Bytes(),
			Topic: &topic,
		},
	}
	res, err := r.validateAggregateAndProof(t.Context(), "", msg)
	assert.NoError(t, err)
	require.Equal(t, pubsub.ValidationAccept, res, "Validated status is false")

	// Should fail with another attestation in the same epoch.
	signedAggregateAndProof.Message.Aggregate.Data.Slot++
	buf = new(bytes.Buffer)
	_, err = p.Encoding().EncodeGossip(buf, signedAggregateAndProof)
	require.NoError(t, err)
	msg = &pubsub.Message{
		Message: &pubsubpb.Message{
			Data:  buf.Bytes(),
			Topic: &topic,
		},
	}

	require.Eventually(t, func() bool {
		res, _ := r.validateAggregateAndProof(t.Context(), "", msg)
		return res != pubsub.ValidationAccept
	}, time.Second, 10*time.Millisecond, "Expected validation to reject duplicate aggregate")
}

func TestValidateAggregateAndProof_BadBlock(t *testing.T) {

	db := dbtest.SetupDB(t)
	p := p2ptest.NewTestP2P(t)

	validators := uint64(256)
	beaconState, privKeys := util.DeterministicGenesisState(t, validators)

	b := util.NewBeaconBlock()
	root, err := b.Block.HashTreeRoot()
	require.NoError(t, err)
	s, err := util.NewBeaconState()
	require.NoError(t, err)
	require.NoError(t, db.SaveState(t.Context(), s, root))

	aggBits := bitfield.NewBitlist(validators / uint64(params.BeaconConfig().SlotsPerEpoch))
	aggBits.SetBitAt(0, true)
	att := &ethpb.Attestation{
		Data: &ethpb.AttestationData{
			BeaconBlockRoot: root[:],
			Source:          &ethpb.Checkpoint{Epoch: 0, Root: bytesutil.PadTo([]byte("hello-world"), 32)},
			Target:          &ethpb.Checkpoint{Epoch: 0, Root: root[:]},
		},
		AggregationBits: aggBits,
	}

	committee, err := helpers.BeaconCommitteeFromState(t.Context(), beaconState, att.Data.Slot, att.Data.CommitteeIndex)
	assert.NoError(t, err)
	attestingIndices, err := attestation.AttestingIndices(att, committee)
	require.NoError(t, err)
	assert.NoError(t, err)
	attesterDomain, err := signing.Domain(beaconState.Fork(), 0, params.BeaconConfig().DomainBeaconAttester, beaconState.GenesisValidatorsRoot())
	assert.NoError(t, err)
	hashTreeRoot, err := signing.ComputeSigningRoot(att.Data, attesterDomain)
	assert.NoError(t, err)
	sigs := make([]bls.Signature, len(attestingIndices))
	for i, indice := range attestingIndices {
		sig := privKeys[indice].Sign(hashTreeRoot[:])
		sigs[i] = sig
	}
	att.Signature = bls.AggregateSignatures(sigs).Marshal()
	ai := committee[0]
	sszUint := primitives.SSZUint64(att.Data.Slot)
	sig, err := signing.ComputeDomainAndSign(beaconState, 0, &sszUint, params.BeaconConfig().DomainSelectionProof, privKeys[ai])
	require.NoError(t, err)

	aggregateAndProof := &ethpb.AggregateAttestationAndProof{
		SelectionProof:  sig,
		Aggregate:       att,
		AggregatorIndex: ai,
	}
	signedAggregateAndProof := &ethpb.SignedAggregateAttestationAndProof{Message: aggregateAndProof}
	signedAggregateAndProof.Signature, err = signing.ComputeDomainAndSign(beaconState, 0, signedAggregateAndProof.Message, params.BeaconConfig().DomainAggregateAndProof, privKeys[ai])
	require.NoError(t, err)

	require.NoError(t, beaconState.SetGenesisTime(time.Now()))
	r := &Service{
		cfg: &config{
			p2p:         p,
			beaconDB:    db,
			initialSync: &mockSync.Sync{IsSyncing: false},
			chain: &mock.ChainService{Genesis: time.Now(),
				State:            beaconState,
				ValidAttestation: true,
				FinalizedCheckPoint: &ethpb.Checkpoint{
					Epoch: 0,
				}},
			attPool:             attestations.NewPool(),
			attestationNotifier: (&mock.ChainService{}).OperationNotifier(),
		},
		seenAggregatedAttestationCache: lruwrpr.New(10),
	}
	r.initCaches()
	// Set beacon block as bad.
	r.setBadBlock(t.Context(), root)
	buf := new(bytes.Buffer)
	_, err = p.Encoding().EncodeGossip(buf, signedAggregateAndProof)
	require.NoError(t, err)

	topic := p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.SignedAggregateAttestationAndProof]()]
	msg := &pubsub.Message{
		Message: &pubsubpb.Message{
			Data:  buf.Bytes(),
			Topic: &topic,
		},
	}
	res, err := r.validateAggregateAndProof(t.Context(), "", msg)
	assert.NotNil(t, err)
	assert.Equal(t, pubsub.ValidationReject, res, "Validated status is true")
}

func TestValidateAggregateAndProof_RejectWhenAttEpochDoesntEqualTargetEpoch(t *testing.T) {
	db := dbtest.SetupDB(t)
	p := p2ptest.NewTestP2P(t)

	validators := uint64(256)
	beaconState, privKeys := util.DeterministicGenesisState(t, validators)

	b := util.NewBeaconBlock()
	util.SaveBlock(t, t.Context(), db, b)
	root, err := b.Block.HashTreeRoot()
	require.NoError(t, err)
	s, err := util.NewBeaconState()
	require.NoError(t, err)
	require.NoError(t, db.SaveState(t.Context(), s, root))

	aggBits := bitfield.NewBitlist(validators / uint64(params.BeaconConfig().SlotsPerEpoch))
	aggBits.SetBitAt(0, true)
	att := &ethpb.Attestation{
		Data: &ethpb.AttestationData{
			BeaconBlockRoot: root[:],
			Source:          &ethpb.Checkpoint{Epoch: 0, Root: bytesutil.PadTo([]byte("hello-world"), 32)},
			Target:          &ethpb.Checkpoint{Epoch: 1, Root: root[:]},
		},
		AggregationBits: aggBits,
	}

	committee, err := helpers.BeaconCommitteeFromState(t.Context(), beaconState, att.Data.Slot, att.Data.CommitteeIndex)
	assert.NoError(t, err)
	attestingIndices, err := attestation.AttestingIndices(att, committee)
	require.NoError(t, err)
	assert.NoError(t, err)
	attesterDomain, err := signing.Domain(beaconState.Fork(), 0, params.BeaconConfig().DomainBeaconAttester, beaconState.GenesisValidatorsRoot())
	assert.NoError(t, err)
	hashTreeRoot, err := signing.ComputeSigningRoot(att.Data, attesterDomain)
	assert.NoError(t, err)
	sigs := make([]bls.Signature, len(attestingIndices))
	for i, indice := range attestingIndices {
		sig := privKeys[indice].Sign(hashTreeRoot[:])
		sigs[i] = sig
	}
	att.Signature = bls.AggregateSignatures(sigs).Marshal()
	ai := committee[0]
	sszUint := primitives.SSZUint64(att.Data.Slot)
	sig, err := signing.ComputeDomainAndSign(beaconState, 0, &sszUint, params.BeaconConfig().DomainSelectionProof, privKeys[ai])
	require.NoError(t, err)
	aggregateAndProof := &ethpb.AggregateAttestationAndProof{
		SelectionProof:  sig,
		Aggregate:       att,
		AggregatorIndex: ai,
	}
	signedAggregateAndProof := &ethpb.SignedAggregateAttestationAndProof{Message: aggregateAndProof}
	signedAggregateAndProof.Signature, err = signing.ComputeDomainAndSign(beaconState, 0, signedAggregateAndProof.Message, params.BeaconConfig().DomainAggregateAndProof, privKeys[ai])
	require.NoError(t, err)

	require.NoError(t, beaconState.SetGenesisTime(time.Now()))
	r := &Service{
		cfg: &config{
			p2p:         p,
			beaconDB:    db,
			initialSync: &mockSync.Sync{IsSyncing: false},
			chain: &mock.ChainService{Genesis: time.Now(),
				State:            beaconState,
				ValidAttestation: true,
				FinalizedCheckPoint: &ethpb.Checkpoint{
					Epoch: 0,
					Root:  att.Data.BeaconBlockRoot,
				}},
			attPool:             attestations.NewPool(),
			attestationNotifier: (&mock.ChainService{}).OperationNotifier(),
		},
		seenAggregatedAttestationCache: lruwrpr.New(10),
	}
	r.initCaches()

	buf := new(bytes.Buffer)
	_, err = p.Encoding().EncodeGossip(buf, signedAggregateAndProof)
	require.NoError(t, err)

	topic := p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.SignedAggregateAttestationAndProof]()]
	msg := &pubsub.Message{
		Message: &pubsubpb.Message{
			Data:  buf.Bytes(),
			Topic: &topic,
		},
	}
	res, err := r.validateAggregateAndProof(t.Context(), "", msg)
	assert.NotNil(t, err)
	assert.Equal(t, pubsub.ValidationReject, res)
}

func Test_SetAggregatorIndexEpochSeen(t *testing.T) {
	db := dbtest.SetupDB(t)
	p := p2ptest.NewTestP2P(t)

	r := &Service{
		cfg: &config{
			p2p:      p,
			beaconDB: db,
		},
		seenAggregatedAttestationCache: lruwrpr.New(10),
	}

	aggIndex := primitives.ValidatorIndex(42)
	epoch := primitives.Epoch(7)

	require.Equal(t, false, r.hasSeenAggregatorIndexEpoch(epoch, aggIndex))
	first := r.setAggregatorIndexEpochSeen(epoch, aggIndex)
	require.Equal(t, true, first)
	require.Equal(t, true, r.hasSeenAggregatorIndexEpoch(epoch, aggIndex))

	second := r.setAggregatorIndexEpochSeen(epoch, aggIndex)
	require.Equal(t, false, second)
}

func TestValidateAggregatedAtt_GloasPayloadNotSeen_IgnoresWithoutFetch(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)

	beaconState, _ := util.DeterministicGenesisStateGloas(t, 64)

	blockRoot := bytesutil.PadTo([]byte("blockroot"), 32)
	cb := primitives.NewAttestationCommitteeBits()
	cb.SetBitAt(0, true)
	aggBits := bitfield.NewBitlist(1)
	aggBits.SetBitAt(0, true)
	att := &ethpb.AttestationElectra{
		Data: &ethpb.AttestationData{
			Slot:            10,
			CommitteeIndex:  1, // payload-present vote
			BeaconBlockRoot: blockRoot,
			Source:          &ethpb.Checkpoint{Root: make([]byte, 32)},
			Target:          &ethpb.Checkpoint{Root: blockRoot},
		},
		AggregationBits: aggBits,
		CommitteeBits:   cb,
		// Garbage signature: the attack relies on it never being checked before the Ignore.
		Signature: make([]byte, fieldparams.BLSSignatureLength),
	}
	signed := &ethpb.SignedAggregateAttestationAndProofElectra{
		Message: &ethpb.AggregateAttestationAndProofElectra{
			Aggregate:      att,
			SelectionProof: make([]byte, fieldparams.BLSSignatureLength),
		},
		Signature: make([]byte, fieldparams.BLSSignatureLength),
	}

	// p2p and beaconDB are deliberately nil: if a fetch is ever reintroduced on this path,
	// requestPayloadEnvelope's peer lookup panics instead of the regression passing silently.
	s := &Service{
		ctx: t.Context(),
		cfg: &config{
			chain: &mock.ChainService{
				State:     beaconState,
				BlockSlot: 9, // attested block is from an earlier slot, so index 1 is legal
			},
		},
		badPayloadCache: lruwrpr.New(10),
	}

	res, err := s.validateAggregatedAtt(t.Context(), signed)
	require.Equal(t, pubsub.ValidationIgnore, res)
	require.ErrorContains(t, "execution payload for attested block has not been seen", err)
}

func TestValidateAggregateAndProof_UnknownBlockRecordsSender(t *testing.T) {
	db := dbtest.SetupDB(t)
	p := p2ptest.NewTestP2P(t)
	chain := &mock.ChainService{
		Genesis:         time.Now().Add(-time.Duration(params.BeaconConfig().SecondsPerSlot) * time.Second),
		ValidatorsRoot:  [32]byte{'A'},
		ForkchoiceRoots: map[[32]byte]bool{},
	}
	r := &Service{
		cfg: &config{
			p2p:                 p,
			beaconDB:            db,
			initialSync:         &mockSync.Sync{IsSyncing: false},
			attPool:             attestations.NewPool(),
			chain:               chain,
			clock:               startup.NewClock(chain.Genesis, chain.ValidatorsRoot),
			attestationNotifier: (&mock.ChainService{}).OperationNotifier(),
		},
		blkRootToPendingAtts: make(map[[32]byte][]any),
	}
	r.initCaches()

	root := [32]byte{'B'}
	aggBits := bitfield.NewBitlist(3)
	aggBits.SetBitAt(0, true)
	att := &ethpb.Attestation{
		Data: &ethpb.AttestationData{
			Slot:            1,
			BeaconBlockRoot: root[:],
			Source:          &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
			Target:          &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
		},
		AggregationBits: aggBits,
		Signature:       make([]byte, fieldparams.BLSSignatureLength),
	}
	signed := &ethpb.SignedAggregateAttestationAndProof{
		Message:   &ethpb.AggregateAttestationAndProof{Aggregate: att, SelectionProof: make([]byte, fieldparams.BLSSignatureLength)},
		Signature: make([]byte, fieldparams.BLSSignatureLength),
	}
	buf := new(bytes.Buffer)
	_, err := p.Encoding().EncodeGossip(buf, signed)
	require.NoError(t, err)
	topic := r.addDigestToTopic(p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.SignedAggregateAttestationAndProof]()], r.currentForkDigest())
	msg := &pubsub.Message{Message: &pubsubpb.Message{Data: buf.Bytes(), Topic: &topic}}

	sender := peer.ID("sender")
	res, err := r.validateAggregateAndProof(t.Context(), sender, msg)
	require.NoError(t, err)
	require.Equal(t, pubsub.ValidationIgnore, res)
	require.Equal(t, 1, len(r.blkRootToPendingAtts[root]))
	require.DeepEqual(t, map[peer.ID]bool{sender: true}, r.pendingAttSenders[root])
}

func TestValidateAggregateAndProof_UnknownBlockKnownTarget(t *testing.T) {
	for _, validSig := range []bool{true, false} {
		t.Run(fmt.Sprintf("valid signature %v", validSig), func(t *testing.T) {
			helpers.ClearCache()
			p := p2ptest.NewTestP2P(t)
			sender := p2ptest.NewTestP2P(t)
			p.Connect(sender)
			requested := blocksByRootRecorder(sender)

			db := dbtest.SetupDB(t)
			validators := uint64(256)
			beaconState, privKeys := util.DeterministicGenesisState(t, validators)
			b := util.NewBeaconBlock()
			util.SaveBlock(t, t.Context(), db, b)
			targetRoot, err := b.Block.HashTreeRoot()
			require.NoError(t, err)
			require.NoError(t, db.SaveState(t.Context(), beaconState, targetRoot))

			unknownRoot := [32]byte{'U'}
			aggBits := bitfield.NewBitlist(validators / uint64(params.BeaconConfig().SlotsPerEpoch))
			aggBits.SetBitAt(0, true)
			att := &ethpb.Attestation{
				Data: &ethpb.AttestationData{
					Slot:            1,
					BeaconBlockRoot: unknownRoot[:],
					Source:          &ethpb.Checkpoint{Epoch: 0, Root: make([]byte, fieldparams.RootLength)},
					Target:          &ethpb.Checkpoint{Epoch: 0, Root: targetRoot[:]},
				},
				AggregationBits: aggBits,
			}
			committee, err := helpers.BeaconCommitteeFromState(t.Context(), beaconState, att.Data.Slot, att.Data.CommitteeIndex)
			require.NoError(t, err)
			attesterDomain, err := signing.Domain(beaconState.Fork(), 0, params.BeaconConfig().DomainBeaconAttester, beaconState.GenesisValidatorsRoot())
			require.NoError(t, err)
			signingRoot, err := signing.ComputeSigningRoot(att.Data, attesterDomain)
			require.NoError(t, err)
			signer := privKeys[committee[0]]
			if !validSig {
				signer = privKeys[committee[1]]
			}
			att.Signature = signer.Sign(signingRoot[:]).Marshal()
			ai := committee[0]
			sszUint := primitives.SSZUint64(att.Data.Slot)
			selection, err := signing.ComputeDomainAndSign(beaconState, 0, &sszUint, params.BeaconConfig().DomainSelectionProof, privKeys[ai])
			require.NoError(t, err)
			signed := &ethpb.SignedAggregateAttestationAndProof{Message: &ethpb.AggregateAttestationAndProof{
				SelectionProof:  selection,
				Aggregate:       att,
				AggregatorIndex: ai,
			}}
			signed.Signature, err = signing.ComputeDomainAndSign(beaconState, 0, signed.Message, params.BeaconConfig().DomainAggregateAndProof, privKeys[ai])
			require.NoError(t, err)

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			chain := &mock.ChainService{
				Genesis:             time.Now().Add(-oneEpoch()),
				DB:                  db,
				State:               beaconState,
				FinalizedCheckPoint: &ethpb.Checkpoint{},
				ForkchoiceRoots:     map[[32]byte]bool{targetRoot: true},
			}
			r := &Service{
				ctx: ctx,
				cfg: &config{
					p2p:                 p,
					beaconDB:            db,
					initialSync:         &mockSync.Sync{IsSyncing: false},
					chain:               chain,
					clock:               startup.NewClock(chain.Genesis, chain.ValidatorsRoot),
					attPool:             attestations.NewPool(),
					attestationNotifier: (&mock.ChainService{}).OperationNotifier(),
				},
				blkRootToPendingAtts:           make(map[[32]byte][]any),
				seenPendingBlocks:              make(map[[32]byte]parentLink),
				seenAggregatedAttestationCache: lruwrpr.New(10),
				signatureChan:                  make(chan *signatureVerifier, verifierLimit),
			}
			r.initCaches()
			go r.verifierRoutine()

			buf := new(bytes.Buffer)
			_, err = p.Encoding().EncodeGossip(buf, signed)
			require.NoError(t, err)
			topic := r.addDigestToTopic(p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.SignedAggregateAttestationAndProof]()], r.currentForkDigest())
			msg := &pubsub.Message{Message: &pubsubpb.Message{Data: buf.Bytes(), Topic: &topic}}

			res, err := r.validateAggregateAndProof(ctx, sender.PeerID(), msg)
			if !validSig {
				require.NotNil(t, err)
				require.Equal(t, pubsub.ValidationReject, res)
				require.Equal(t, 0, len(r.blkRootToPendingAtts[unknownRoot]))
				select {
				case got := <-requested:
					t.Fatalf("block %#x was requested for an invalid aggregate", got)
				case <-time.After(200 * time.Millisecond):
				}
				return
			}
			require.NoError(t, err)
			require.Equal(t, pubsub.ValidationIgnore, res)
			require.Equal(t, 1, len(r.blkRootToPendingAtts[unknownRoot]))
			select {
			case got := <-requested:
				require.Equal(t, unknownRoot, got)
			case <-time.After(5 * time.Second):
				t.Fatal("block was not requested from the sender")
			}
		})
	}
}

func TestValidateAggregateAndProof_NotOneCommitteeBit(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	params.SetGenesisFork(t, params.BeaconConfig().Copy(), version.Electra)

	p := p2ptest.NewTestP2P(t)
	chain := &mock.ChainService{Genesis: time.Now()}
	r := &Service{
		cfg: &config{
			p2p:         p,
			initialSync: &mockSync.Sync{IsSyncing: false},
			chain:       chain,
			clock:       startup.NewClock(chain.Genesis, chain.ValidatorsRoot),
		},
	}
	r.initCaches()
	// Without the committee bits check, a seen aggregator makes the validator return IGNORE.
	require.Equal(t, true, r.setAggregatorIndexEpochSeen(0, 0))
	topic := r.addDigestToTopic(p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.SignedAggregateAttestationAndProof]()], r.currentForkDigest())

	for _, committees := range [][]uint64{{}, {0, 1}} {
		committeeBits := primitives.NewAttestationCommitteeBits()
		for _, c := range committees {
			committeeBits.SetBitAt(c, true)
		}
		signed := &ethpb.SignedAggregateAttestationAndProofElectra{
			Message: &ethpb.AggregateAttestationAndProofElectra{
				Aggregate: &ethpb.AttestationElectra{
					Data: &ethpb.AttestationData{
						Slot:            1,
						BeaconBlockRoot: make([]byte, fieldparams.RootLength),
						Source:          &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
						Target:          &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
					},
					AggregationBits: bitfield.NewBitlist(2),
					CommitteeBits:   committeeBits,
					Signature:       make([]byte, fieldparams.BLSSignatureLength),
				},
				SelectionProof: make([]byte, fieldparams.BLSSignatureLength),
			},
			Signature: make([]byte, fieldparams.BLSSignatureLength),
		}
		buf := new(bytes.Buffer)
		_, err := p.Encoding().EncodeGossip(buf, signed)
		require.NoError(t, err)
		msg := &pubsub.Message{Message: &pubsubpb.Message{Data: buf.Bytes(), Topic: &topic}}

		res, err := r.validateAggregateAndProof(t.Context(), "", msg)
		require.ErrorContains(t, fmt.Sprintf("aggregate has %d committee bits set", len(committees)), err)
		require.Equal(t, pubsub.ValidationReject, res)
	}
}

func TestValidateAggregateAndProof_BitsLengthDiffersFromPooled(t *testing.T) {
	for _, experimental := range []bool{false, true} {
		t.Run(fmt.Sprintf("experimental pool %t", experimental), func(t *testing.T) {
			params.SetupTestConfigCleanup(t)
			params.SetGenesisFork(t, params.BeaconConfig().Copy(), version.Electra)
			resetCfg := features.InitWithReset(&features.Flags{EnableExperimentalAttestationPool: experimental})
			defer resetCfg()

			db := dbtest.SetupDB(t)
			p := p2ptest.NewTestP2P(t)
			beaconState, _ := util.DeterministicGenesisStateElectra(t, 64)
			b := util.NewBeaconBlockElectra()
			util.SaveBlock(t, t.Context(), db, b)
			root, err := b.Block.HashTreeRoot()
			require.NoError(t, err)
			require.NoError(t, db.SaveState(t.Context(), beaconState, root))
			committee, err := helpers.BeaconCommitteeFromState(t.Context(), beaconState, 1, 0)
			require.NoError(t, err)

			newAggregate := func(bits bitfield.Bitlist) *ethpb.AttestationElectra {
				committeeBits := primitives.NewAttestationCommitteeBits()
				committeeBits.SetBitAt(0, true)
				return &ethpb.AttestationElectra{
					Data: &ethpb.AttestationData{
						Slot:            1,
						BeaconBlockRoot: root[:],
						Source:          &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
						Target:          &ethpb.Checkpoint{Root: root[:]},
					},
					AggregationBits: bits,
					CommitteeBits:   committeeBits,
					Signature:       make([]byte, fieldparams.BLSSignatureLength),
				}
			}
			pooledBits := bitfield.NewBitlist(uint64(len(committee)))
			for i := range committee {
				pooledBits.SetBitAt(uint64(i), true)
			}
			pooled := newAggregate(pooledBits)
			longBits := bitfield.NewBitlist(uint64(len(committee)) + 1)
			longBits.SetBitAt(0, true)
			signed := &ethpb.SignedAggregateAttestationAndProofElectra{
				Message: &ethpb.AggregateAttestationAndProofElectra{
					Aggregate:      newAggregate(longBits),
					SelectionProof: make([]byte, fieldparams.BLSSignatureLength),
				},
				Signature: make([]byte, fieldparams.BLSSignatureLength),
			}

			chain := &mock.ChainService{
				Genesis: time.Now().Add(-time.Duration(params.BeaconConfig().SecondsPerSlot) * time.Second),
				DB:      db,
				State:   beaconState,
			}
			r := &Service{
				cfg: &config{
					p2p:                 p,
					beaconDB:            db,
					initialSync:         &mockSync.Sync{IsSyncing: false},
					attPool:             attestations.NewPool(),
					attestationCache:    cache.NewAttestationCache(),
					chain:               chain,
					clock:               startup.NewClock(chain.Genesis, chain.ValidatorsRoot),
					attestationNotifier: (&mock.ChainService{}).OperationNotifier(),
				},
				blkRootToPendingAtts: make(map[[32]byte][]any),
			}
			r.initCaches()
			if experimental {
				require.NoError(t, r.cfg.attestationCache.Add(pooled))
			} else {
				require.NoError(t, r.cfg.attPool.SaveAggregatedAttestation(pooled))
			}

			buf := new(bytes.Buffer)
			_, err = p.Encoding().EncodeGossip(buf, signed)
			require.NoError(t, err)
			topic := r.addDigestToTopic(p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.SignedAggregateAttestationAndProof]()], r.currentForkDigest())
			msg := &pubsub.Message{Message: &pubsubpb.Message{Data: buf.Bytes(), Topic: &topic}}

			res, err := r.validateAggregateAndProof(t.Context(), "", msg)
			require.ErrorContains(t, "wanted participants bitfield length", err)
			require.Equal(t, pubsub.ValidationReject, res)
		})
	}
}
