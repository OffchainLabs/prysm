package sync

import (
	"bytes"
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/OffchainLabs/go-bitfield"
	mockChain "github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	dbtest "github.com/OffchainLabs/prysm/v7/beacon-chain/db/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p"
	p2ptest "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/startup"
	mockSync "github.com/OffchainLabs/prysm/v7/beacon-chain/sync/initial-sync/testing"
	lruwrpr "github.com/OffchainLabs/prysm/v7/cache/lru"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
	pubsubpb "github.com/libp2p/go-libp2p-pubsub/pb"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/pkg/errors"
)

func TestService_validateCommitteeIndexBeaconAttestation(t *testing.T) {
	p := p2ptest.NewTestP2P(t)
	db := dbtest.SetupDB(t)
	chain := &mockChain.ChainService{
		// 1 slot ago.
		Genesis:          time.Now().Add(time.Duration(-1*int64(params.BeaconConfig().SecondsPerSlot)) * time.Second),
		ValidatorsRoot:   [32]byte{'A'},
		ValidAttestation: true,
		DB:               db,
		Optimistic:       true,
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s := &Service{
		ctx: ctx,
		cfg: &config{
			initialSync:         &mockSync.Sync{IsSyncing: false},
			p2p:                 p,
			beaconDB:            db,
			chain:               chain,
			clock:               startup.NewClock(chain.Genesis, chain.ValidatorsRoot),
			attestationNotifier: (&mockChain.ChainService{}).OperationNotifier(),
		},
		blkRootToPendingAtts:             make(map[[32]byte][]any),
		seenUnAggregatedAttestationCache: lruwrpr.New(10),
		signatureChan:                    make(chan *signatureVerifier, verifierLimit),
	}
	s.initCaches()
	go s.verifierRoutine()

	invalidRoot := [32]byte{'A', 'B', 'C', 'D'}
	s.setBadBlock(ctx, invalidRoot)

	digest := s.currentForkDigest()

	blk := util.NewBeaconBlock()
	blk.Block.Slot = 1
	util.SaveBlock(t, ctx, db, blk)

	validBlockRoot, err := blk.Block.HashTreeRoot()
	require.NoError(t, err)
	chain.FinalizedCheckPoint = &ethpb.Checkpoint{
		Root:  validBlockRoot[:],
		Epoch: 0,
	}

	validators := uint64(64)
	savedState, keys := util.DeterministicGenesisState(t, validators)
	require.NoError(t, savedState.SetSlot(1))
	require.NoError(t, db.SaveState(t.Context(), savedState, validBlockRoot))
	chain.State = savedState

	tests := []struct {
		name                      string
		msg                       ethpb.Att
		topic                     string
		validAttestationSignature bool
		want                      bool
	}{
		{
			name: "valid attestation signature",
			msg: &ethpb.Attestation{
				AggregationBits: bitfield.Bitlist{0b101},
				Data: &ethpb.AttestationData{
					BeaconBlockRoot: validBlockRoot[:],
					CommitteeIndex:  0,
					Slot:            1,
					Target: &ethpb.Checkpoint{
						Epoch: 0,
						Root:  validBlockRoot[:],
					},
					Source: &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
				},
			},
			topic:                     fmt.Sprintf("/eth2/%x/beacon_attestation_1", digest) + p.Encoding().ProtocolSuffix(),
			validAttestationSignature: true,
			want:                      true,
		},
		{
			name: "valid attestation signature with nil topic",
			msg: &ethpb.Attestation{
				AggregationBits: bitfield.Bitlist{0b101},
				Data: &ethpb.AttestationData{
					BeaconBlockRoot: validBlockRoot[:],
					CommitteeIndex:  0,
					Slot:            1,
					Target: &ethpb.Checkpoint{
						Epoch: 0,
						Root:  validBlockRoot[:],
					},
					Source: &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
				},
			},
			topic:                     "",
			validAttestationSignature: true,
			want:                      false,
		},
		{
			name: "bad target epoch",
			msg: &ethpb.Attestation{
				AggregationBits: bitfield.Bitlist{0b101},
				Data: &ethpb.AttestationData{
					BeaconBlockRoot: validBlockRoot[:],
					CommitteeIndex:  0,
					Slot:            1,
					Target: &ethpb.Checkpoint{
						Epoch: 10,
						Root:  validBlockRoot[:],
					},
					Source: &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
				},
			},
			topic:                     fmt.Sprintf("/eth2/%x/beacon_attestation_1", digest) + p.Encoding().ProtocolSuffix(),
			validAttestationSignature: true,
			want:                      false,
		},
		{
			name: "already seen",
			msg: &ethpb.Attestation{
				AggregationBits: bitfield.Bitlist{0b101},
				Data: &ethpb.AttestationData{
					BeaconBlockRoot: validBlockRoot[:],
					CommitteeIndex:  0,
					Slot:            1,
					Target:          &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
					Source:          &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
				},
			},
			topic:                     fmt.Sprintf("/eth2/%x/beacon_attestation_1", digest) + p.Encoding().ProtocolSuffix(),
			validAttestationSignature: true,
			want:                      false,
		},
		{
			name: "invalid beacon block",
			msg: &ethpb.Attestation{
				AggregationBits: bitfield.Bitlist{0b101},
				Data: &ethpb.AttestationData{
					BeaconBlockRoot: invalidRoot[:],
					CommitteeIndex:  0,
					Slot:            1,
					Target:          &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
					Source:          &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
				},
			},
			topic:                     fmt.Sprintf("/eth2/%x/beacon_attestation_1", digest) + p.Encoding().ProtocolSuffix(),
			validAttestationSignature: true,
			want:                      false,
		},
		{
			name: "committee index exceeds committee length",
			msg: &ethpb.Attestation{
				AggregationBits: bitfield.Bitlist{0b101},
				Data: &ethpb.AttestationData{
					BeaconBlockRoot: validBlockRoot[:],
					CommitteeIndex:  4,
					Slot:            1,
					Target:          &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
					Source:          &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
				},
			},
			topic:                     fmt.Sprintf("/eth2/%x/beacon_attestation_2", digest) + p.Encoding().ProtocolSuffix(),
			validAttestationSignature: true,
			want:                      false,
		},
		{
			name: "wrong committee index",
			msg: &ethpb.Attestation{
				AggregationBits: bitfield.Bitlist{0b101},
				Data: &ethpb.AttestationData{
					BeaconBlockRoot: validBlockRoot[:],
					CommitteeIndex:  2,
					Slot:            1,
					Target:          &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
					Source:          &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
				},
			},
			topic:                     fmt.Sprintf("/eth2/%x/beacon_attestation_2", digest) + p.Encoding().ProtocolSuffix(),
			validAttestationSignature: true,
			want:                      false,
		},
		{
			name: "already aggregated",
			msg: &ethpb.Attestation{
				AggregationBits: bitfield.Bitlist{0b1011},
				Data: &ethpb.AttestationData{
					BeaconBlockRoot: validBlockRoot[:],
					CommitteeIndex:  1,
					Slot:            1,
					Target:          &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
					Source:          &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
				},
			},
			topic:                     fmt.Sprintf("/eth2/%x/beacon_attestation_1", digest) + p.Encoding().ProtocolSuffix(),
			validAttestationSignature: true,
			want:                      false,
		},
		{
			name: "missing block",
			msg: &ethpb.Attestation{
				AggregationBits: bitfield.Bitlist{0b101},
				Data: &ethpb.AttestationData{
					BeaconBlockRoot: bytesutil.PadTo([]byte("missing"), fieldparams.RootLength),
					CommitteeIndex:  1,
					Slot:            1,
					Target:          &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
					Source:          &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
				},
			},
			topic:                     fmt.Sprintf("/eth2/%x/beacon_attestation_1", digest) + p.Encoding().ProtocolSuffix(),
			validAttestationSignature: true,
			want:                      false,
		},
		{
			name: "invalid attestation",
			msg: &ethpb.Attestation{
				AggregationBits: bitfield.Bitlist{0b101},
				Data: &ethpb.AttestationData{
					BeaconBlockRoot: validBlockRoot[:],
					CommitteeIndex:  1,
					Slot:            1,
					Target:          &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
					Source:          &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
				},
			},
			topic:                     fmt.Sprintf("/eth2/%x/beacon_attestation_1", digest) + p.Encoding().ProtocolSuffix(),
			validAttestationSignature: false,
			want:                      false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			helpers.ClearCache()
			chain.ValidAttestation = tt.validAttestationSignature
			if tt.validAttestationSignature {
				com, err := helpers.BeaconCommitteeFromState(t.Context(), savedState, tt.msg.GetData().Slot, tt.msg.GetData().CommitteeIndex)
				require.NoError(t, err)
				domain, err := signing.Domain(savedState.Fork(), tt.msg.GetData().Target.Epoch, params.BeaconConfig().DomainBeaconAttester, savedState.GenesisValidatorsRoot())
				require.NoError(t, err)
				attRoot, err := signing.ComputeSigningRoot(tt.msg.GetData(), domain)
				require.NoError(t, err)
				for i := 0; ; i++ {
					if tt.msg.GetAggregationBits().BitAt(uint64(i)) {
						tt.msg.SetSignature(keys[com[i]].Sign(attRoot[:]).Marshal())
						break
					}
				}
			} else {
				tt.msg.SetSignature(make([]byte, 96))
			}
			buf := new(bytes.Buffer)
			_, err := p.Encoding().EncodeGossip(buf, tt.msg)
			require.NoError(t, err)
			m := &pubsub.Message{
				Message: &pubsubpb.Message{
					Data:  buf.Bytes(),
					Topic: &tt.topic,
				},
			}
			if tt.topic == "" {
				m.Message.Topic = nil
			}

			res, err := s.validateCommitteeIndexBeaconAttestation(ctx, "", m)
			received := res == pubsub.ValidationAccept
			if received != tt.want {
				t.Fatalf("Did not received wanted validation. Got %v, wanted %v", !tt.want, tt.want)
			}
			if tt.want && err != nil {
				t.Errorf("Non nil error returned: %v", err)
			}
			if tt.want && m.ValidatorData == nil {
				t.Error("Expected validator data to be set")
			}
		})
	}
}

func TestService_validateCommitteeIndexBeaconAttestationElectra(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	params.BeaconConfig().InitializeForkSchedule()

	p := p2ptest.NewTestP2P(t)
	db := dbtest.SetupDB(t)
	currentSlot := 1 + (primitives.Slot(params.BeaconConfig().ElectraForkEpoch) * params.BeaconConfig().SlotsPerEpoch)
	genesisOffset := time.Duration(currentSlot) * time.Duration(params.BeaconConfig().SecondsPerSlot) * time.Second
	chain := &mockChain.ChainService{
		Genesis:          time.Now().Add(-1 * genesisOffset),
		ValidatorsRoot:   params.BeaconConfig().GenesisValidatorsRoot,
		ValidAttestation: true,
		DB:               db,
		Optimistic:       true,
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s := &Service{
		ctx: ctx,
		cfg: &config{
			initialSync:         &mockSync.Sync{IsSyncing: false},
			p2p:                 p,
			beaconDB:            db,
			chain:               chain,
			clock:               startup.NewClock(chain.Genesis, chain.ValidatorsRoot),
			attestationNotifier: (&mockChain.ChainService{}).OperationNotifier(),
		},
		blkRootToPendingAtts:             make(map[[32]byte][]any),
		seenUnAggregatedAttestationCache: lruwrpr.New(10),
		signatureChan:                    make(chan *signatureVerifier, verifierLimit),
	}
	require.Equal(t, currentSlot, s.cfg.clock.CurrentSlot())
	s.initCaches()
	go s.verifierRoutine()

	digest := s.currentForkDigest()

	blk := util.NewBeaconBlock()
	blk.Block.Slot = s.cfg.clock.CurrentSlot()
	util.SaveBlock(t, ctx, db, blk)

	validBlockRoot, err := blk.Block.HashTreeRoot()
	require.NoError(t, err)
	chain.FinalizedCheckPoint = &ethpb.Checkpoint{
		Root:  validBlockRoot[:],
		Epoch: 0,
	}

	validators := uint64(64)
	savedState, keys := util.DeterministicGenesisState(t, validators)
	require.NoError(t, savedState.SetSlot(s.cfg.clock.CurrentSlot()))
	require.NoError(t, db.SaveState(t.Context(), savedState, validBlockRoot))
	chain.State = savedState
	committee, err := helpers.BeaconCommitteeFromState(ctx, savedState, s.cfg.clock.CurrentSlot(), 0)
	require.NoError(t, err)

	tests := []struct {
		name string
		msg  ethpb.Att
		want bool
	}{
		{
			name: "valid",
			msg: &ethpb.SingleAttestation{
				Data: &ethpb.AttestationData{
					BeaconBlockRoot: validBlockRoot[:],
					CommitteeIndex:  0,
					Slot:            s.cfg.clock.CurrentSlot(),
					Target: &ethpb.Checkpoint{
						Epoch: s.cfg.clock.CurrentEpoch(),
						Root:  validBlockRoot[:],
					},
					Source: &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
				},
				AttesterIndex: committee[0],
			},
			want: true,
		},
		{
			name: "non-zero committee index in att data",
			msg: &ethpb.SingleAttestation{
				Data: &ethpb.AttestationData{
					BeaconBlockRoot: validBlockRoot[:],
					CommitteeIndex:  1,
					Slot:            s.cfg.clock.CurrentSlot(),
					Target: &ethpb.Checkpoint{
						Epoch: s.cfg.clock.CurrentEpoch(),
						Root:  validBlockRoot[:],
					},
					Source: &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
				},
				AttesterIndex: committee[0],
			},
			want: false,
		},
		{
			name: "attesting index not in committee",
			msg: &ethpb.SingleAttestation{
				Data: &ethpb.AttestationData{
					BeaconBlockRoot: validBlockRoot[:],
					CommitteeIndex:  1,
					Slot:            s.cfg.clock.CurrentSlot(),
					Target: &ethpb.Checkpoint{
						Epoch: s.cfg.clock.CurrentEpoch(),
						Root:  validBlockRoot[:],
					},
					Source: &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
				},
				AttesterIndex: 999999,
			},
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			helpers.ClearCache()
			com, err := helpers.BeaconCommitteeFromState(t.Context(), savedState, tt.msg.GetData().Slot, tt.msg.GetData().CommitteeIndex)
			require.NoError(t, err)
			domain, err := signing.Domain(savedState.Fork(), tt.msg.GetData().Target.Epoch, params.BeaconConfig().DomainBeaconAttester, savedState.GenesisValidatorsRoot())
			require.NoError(t, err)
			attRoot, err := signing.ComputeSigningRoot(tt.msg.GetData(), domain)
			require.NoError(t, err)
			tt.msg.SetSignature(keys[com[0]].Sign(attRoot[:]).Marshal())
			buf := new(bytes.Buffer)
			_, err = p.Encoding().EncodeGossip(buf, tt.msg)
			require.NoError(t, err)
			topic := fmt.Sprintf("/eth2/%x/beacon_attestation_1", digest) + p.Encoding().ProtocolSuffix()
			m := &pubsub.Message{
				Message: &pubsubpb.Message{
					Data:  buf.Bytes(),
					Topic: &topic,
				},
			}

			res, err := s.validateCommitteeIndexBeaconAttestation(ctx, "", m)
			received := res == pubsub.ValidationAccept
			if received != tt.want {
				t.Fatalf("Did not received wanted validation. Got %v, wanted %v", !tt.want, tt.want)
			}
			if tt.want && err != nil {
				t.Errorf("Non nil error returned: %v", err)
			}
			if tt.want && m.ValidatorData == nil {
				t.Error("Expected validator data to be set")
			}
		})
	}
}

func TestService_setSeenUnaggregatedAtt(t *testing.T) {
	s := NewService(t.Context(), WithP2P(p2ptest.NewTestP2P(t)))

	// Helper function to generate key and handle errors in tests
	generateKey := func(t *testing.T, att ethpb.Att) string {
		key, err := generateUnaggregatedAttCacheKey(att)
		require.NoError(t, err)
		return key
	}

	t.Run("phase0", func(t *testing.T) {
		s.initCaches()

		s0c0a0 := &ethpb.Attestation{
			Data:            &ethpb.AttestationData{Slot: 0, CommitteeIndex: 0},
			AggregationBits: bitfield.Bitlist{0b1001},
		}
		s0c0a1 := &ethpb.Attestation{
			Data:            &ethpb.AttestationData{Slot: 0, CommitteeIndex: 0},
			AggregationBits: bitfield.Bitlist{0b1010},
		}
		s0c0a2 := &ethpb.Attestation{
			Data:            &ethpb.AttestationData{Slot: 0, CommitteeIndex: 0},
			AggregationBits: bitfield.Bitlist{0b1100},
		}
		s0c1a0 := &ethpb.Attestation{
			Data:            &ethpb.AttestationData{Slot: 0, CommitteeIndex: 1},
			AggregationBits: bitfield.Bitlist{0b1001},
		}
		s0c2a0 := &ethpb.Attestation{
			Data:            &ethpb.AttestationData{Slot: 0, CommitteeIndex: 2},
			AggregationBits: bitfield.Bitlist{0b1001},
		}
		s1c0a0 := &ethpb.Attestation{
			Data:            &ethpb.AttestationData{Slot: 1, CommitteeIndex: 0},
			AggregationBits: bitfield.Bitlist{0b1001},
		}
		s2c0a0 := &ethpb.Attestation{
			Data:            &ethpb.AttestationData{Slot: 2, CommitteeIndex: 0},
			AggregationBits: bitfield.Bitlist{0b1001},
		}
		s3c0a0 := &ethpb.Attestation{
			Data:            &ethpb.AttestationData{Slot: 3, CommitteeIndex: 0},
			AggregationBits: bitfield.Bitlist{0b1001},
		}

		t.Run("empty cache", func(t *testing.T) {
			key := generateKey(t, s0c0a0)
			assert.Equal(t, false, s.hasSeenUnaggregatedAtt(key))
		})
		t.Run("ok", func(t *testing.T) {
			key := generateKey(t, s0c0a0)
			first := s.setSeenUnaggregatedAtt(key)
			assert.Equal(t, true, s.hasSeenUnaggregatedAtt(key))
			assert.Equal(t, true, first)
		})
		t.Run("already seen", func(t *testing.T) {
			key := generateKey(t, s3c0a0)
			first := s.setSeenUnaggregatedAtt(key)
			assert.Equal(t, true, s.hasSeenUnaggregatedAtt(key))
			assert.Equal(t, true, first)
			first = s.setSeenUnaggregatedAtt(key)
			assert.Equal(t, true, s.hasSeenUnaggregatedAtt(key))
			assert.Equal(t, false, first)
		})
		t.Run("different slot", func(t *testing.T) {
			key1 := generateKey(t, s1c0a0)
			key2 := generateKey(t, s2c0a0)
			first := s.setSeenUnaggregatedAtt(key1)
			assert.Equal(t, false, s.hasSeenUnaggregatedAtt(key2))
			assert.Equal(t, true, first)
		})
		t.Run("different committee index", func(t *testing.T) {
			key1 := generateKey(t, s0c1a0)
			key2 := generateKey(t, s0c2a0)
			first := s.setSeenUnaggregatedAtt(key1)
			assert.Equal(t, false, s.hasSeenUnaggregatedAtt(key2))
			assert.Equal(t, true, first)
		})
		t.Run("different bit", func(t *testing.T) {
			key1 := generateKey(t, s0c0a1)
			key2 := generateKey(t, s0c0a2)
			first := s.setSeenUnaggregatedAtt(key1)
			assert.Equal(t, false, s.hasSeenUnaggregatedAtt(key2))
			assert.Equal(t, true, first)
		})
		t.Run("0 bits set is considered not seen", func(t *testing.T) {
			a := &ethpb.Attestation{AggregationBits: bitfield.Bitlist{0b1000}}
			_, err := generateUnaggregatedAttCacheKey(a)
			require.Equal(t, err != nil, true, "Should error because no bits set is invalid")
		})
		t.Run("multiple bits set is considered not seen", func(t *testing.T) {
			a := &ethpb.Attestation{AggregationBits: bitfield.Bitlist{0b1111}}
			_, err := generateUnaggregatedAttCacheKey(a)
			require.Equal(t, err != nil, true, "Should error because no bits set is invalid")
		})
	})
	t.Run("electra", func(t *testing.T) {
		s.initCaches()

		s0c0a0 := &ethpb.SingleAttestation{
			Data:          &ethpb.AttestationData{Slot: 0},
			CommitteeId:   0,
			AttesterIndex: 0,
		}
		s0c0a1 := &ethpb.SingleAttestation{
			Data:          &ethpb.AttestationData{Slot: 0},
			CommitteeId:   0,
			AttesterIndex: 1,
		}
		s0c0a2 := &ethpb.SingleAttestation{
			Data:          &ethpb.AttestationData{Slot: 0},
			CommitteeId:   0,
			AttesterIndex: 2,
		}
		s0c1a0 := &ethpb.SingleAttestation{
			Data:          &ethpb.AttestationData{Slot: 0},
			CommitteeId:   1,
			AttesterIndex: 0,
		}
		s0c2a0 := &ethpb.SingleAttestation{
			Data:          &ethpb.AttestationData{Slot: 0},
			CommitteeId:   2,
			AttesterIndex: 0,
		}
		s1c0a0 := &ethpb.SingleAttestation{
			Data:          &ethpb.AttestationData{Slot: 1},
			CommitteeId:   0,
			AttesterIndex: 0,
		}
		s2c0a0 := &ethpb.SingleAttestation{
			Data:          &ethpb.AttestationData{Slot: 2},
			CommitteeId:   0,
			AttesterIndex: 0,
		}
		s3c0a0 := &ethpb.SingleAttestation{
			Data:          &ethpb.AttestationData{Slot: 2},
			CommitteeId:   0,
			AttesterIndex: 0,
		}

		t.Run("empty cache", func(t *testing.T) {
			key := generateKey(t, s0c0a0)
			assert.Equal(t, false, s.hasSeenUnaggregatedAtt(key))
		})
		t.Run("ok", func(t *testing.T) {
			key := generateKey(t, s0c0a0)
			first := s.setSeenUnaggregatedAtt(key)
			assert.Equal(t, true, s.hasSeenUnaggregatedAtt(key))
			assert.Equal(t, true, first)
		})
		t.Run("different slot", func(t *testing.T) {
			key1 := generateKey(t, s1c0a0)
			key2 := generateKey(t, s2c0a0)
			first := s.setSeenUnaggregatedAtt(key1)
			assert.Equal(t, false, s.hasSeenUnaggregatedAtt(key2))
			assert.Equal(t, true, first)
		})
		t.Run("already seen", func(t *testing.T) {
			key := generateKey(t, s3c0a0)
			first := s.setSeenUnaggregatedAtt(key)
			assert.Equal(t, true, s.hasSeenUnaggregatedAtt(key))
			assert.Equal(t, true, first)
			first = s.setSeenUnaggregatedAtt(key)
			assert.Equal(t, true, s.hasSeenUnaggregatedAtt(key))
			assert.Equal(t, false, first)
		})
		t.Run("different committee index", func(t *testing.T) {
			key1 := generateKey(t, s0c1a0)
			key2 := generateKey(t, s0c2a0)
			first := s.setSeenUnaggregatedAtt(key1)
			assert.Equal(t, false, s.hasSeenUnaggregatedAtt(key2))
			assert.Equal(t, true, first)
		})
		t.Run("different attester", func(t *testing.T) {
			key1 := generateKey(t, s0c0a1)
			key2 := generateKey(t, s0c0a2)
			first := s.setSeenUnaggregatedAtt(key1)
			assert.Equal(t, false, s.hasSeenUnaggregatedAtt(key2))
			assert.Equal(t, true, first)
		})
		t.Run("single attestation is considered not seen", func(t *testing.T) {
			a := &ethpb.AttestationElectra{}
			_, err := generateUnaggregatedAttCacheKey(a)
			require.Equal(t, err != nil, true, "Should error because no bits set is invalid")
		})
	})
}

func Test_validateCommitteeIndexAndCount_Boundary(t *testing.T) {
	ctx := t.Context()

	// Create a minimal state with a known number of validators.
	validators := uint64(64)
	bs, _ := util.DeterministicGenesisState(t, validators)
	require.NoError(t, bs.SetSlot(1))

	s := &Service{}

	// Build a minimal Phase0 attestation (unaggregated path).
	att := &ethpb.Attestation{
		Data: &ethpb.AttestationData{
			Slot:           1,
			CommitteeIndex: 0,
		},
	}

	// First call to obtain the active validator count used to derive committees per slot.
	_, valCount, res, err := s.validateCommitteeIndexAndCount(ctx, att, bs)
	require.NoError(t, err)
	require.Equal(t, pubsub.ValidationAccept, res)

	count := helpers.SlotCommitteeCount(valCount)

	// committee_index == count - 1 should be accepted.
	att.Data.CommitteeIndex = primitives.CommitteeIndex(count - 1)
	_, _, res, err = s.validateCommitteeIndexAndCount(ctx, att, bs)
	require.NoError(t, err)
	require.Equal(t, pubsub.ValidationAccept, res)

	// committee_index == count should be rejected (out of range).
	att.Data.CommitteeIndex = primitives.CommitteeIndex(count)
	_, _, res, err = s.validateCommitteeIndexAndCount(ctx, att, bs)
	require.ErrorContains(t, "committee index", err)
	require.Equal(t, pubsub.ValidationReject, res)
}

func Test_validateGloasCommitteeIndex(t *testing.T) {
	blockRoot := bytesutil.PadTo([]byte("blockroot"), 32)
	blockRoot32 := bytesutil.ToBytes32(blockRoot)

	tests := []struct {
		name            string
		committeeIndex  primitives.CommitteeIndex
		attestationSlot primitives.Slot
		blockSlot       primitives.Slot
		hasFullNode     bool
		hasBadPayload   bool
		wantResult      pubsub.ValidationResult
		wantErr         string
	}{
		{
			name:            "committee index >= 2 should reject",
			committeeIndex:  2,
			attestationSlot: 10,
			blockSlot:       10,
			wantResult:      pubsub.ValidationReject,
			wantErr:         "committee index must be < 2",
		},
		{
			name:            "committee index 0 should accept",
			committeeIndex:  0,
			attestationSlot: 10,
			blockSlot:       10,
			wantResult:      pubsub.ValidationAccept,
			wantErr:         "",
		},
		{
			name:            "committee index 1 same-slot should reject",
			committeeIndex:  1,
			attestationSlot: 10,
			blockSlot:       10,
			wantResult:      pubsub.ValidationReject,
			wantErr:         "same slot attestations must use committee index 0",
		},
		{
			name:            "committee index 1 different-slot with bad payload should reject",
			committeeIndex:  1,
			attestationSlot: 10,
			blockSlot:       9,
			hasBadPayload:   true,
			wantResult:      pubsub.ValidationReject,
			wantErr:         "execution payload for attested block is invalid",
		},
		{
			name:            "committee index 1 different-slot without full node should ignore",
			committeeIndex:  1,
			attestationSlot: 10,
			blockSlot:       9,
			hasFullNode:     false,
			wantResult:      pubsub.ValidationIgnore,
			wantErr:         "execution payload for attested block has not been seen",
		},
		{
			name:            "committee index 1 different-slot with full node should accept",
			committeeIndex:  1,
			attestationSlot: 10,
			blockSlot:       9,
			hasFullNode:     true,
			wantResult:      pubsub.ValidationAccept,
			wantErr:         "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := &mockChain.ChainService{
				BlockSlot:           tt.blockSlot,
				FinalizedCheckPoint: &ethpb.Checkpoint{Root: make([]byte, 32)},
			}
			if tt.hasFullNode {
				mc.ForkchoiceRoots = map[[32]byte]bool{blockRoot32: true}
			}

			s := &Service{
				ctx: t.Context(),
				cfg: &config{
					chain: mc,
				},
				badPayloadCache: lruwrpr.New(10),
			}
			if tt.hasBadPayload {
				s.badPayloadCache.Add(string(blockRoot32[:]), true)
			}

			data := &ethpb.AttestationData{
				Slot:            tt.attestationSlot,
				CommitteeIndex:  tt.committeeIndex,
				BeaconBlockRoot: blockRoot,
			}

			result, err := s.validateGloasCommitteeIndex(data)

			require.Equal(t, tt.wantResult, result)
			if tt.wantErr != "" {
				require.ErrorContains(t, tt.wantErr, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestService_validateUnaggregatedAttTopic_SubnetMatch(t *testing.T) {
	ctx := t.Context()
	p := p2ptest.NewTestP2P(t)
	s := &Service{cfg: &config{p2p: p, clock: startup.NewClock(time.Now(), [32]byte{}, startup.WithSlotAsNow(1))}}

	st, _ := util.DeterministicGenesisState(t, 64)
	require.NoError(t, st.SetSlot(1))

	att := &ethpb.Attestation{
		AggregationBits: bitfield.Bitlist{0b101},
		Data: &ethpb.AttestationData{
			Slot:           1,
			CommitteeIndex: 0,
			Target:         &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
			Source:         &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
		},
	}

	epoch := slots.ToEpoch(att.Data.Slot)
	valCount, err := helpers.ActiveValidatorCount(ctx, st, epoch)
	require.NoError(t, err)
	subnet := helpers.ComputeSubnetForAttestation(valCount, att)
	digest := params.ForkDigest(epoch)
	base := fmt.Sprintf(p2p.AttestationSubnetTopicFormat, digest, subnet)
	suffix := p.Encoding().ProtocolSuffix()

	tests := []struct {
		name  string
		topic string
		want  pubsub.ValidationResult
	}{
		{"correct subnet", base + suffix, pubsub.ValidationAccept},
		// base ends in the subnet digits; appending another digit must not still match.
		{"subnet that shares a prefix", base + "0" + suffix, pubsub.ValidationReject},
		{"different subnet", fmt.Sprintf(p2p.AttestationSubnetTopicFormat, digest, subnet+1) + suffix, pubsub.ValidationReject},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := s.validateUnaggregatedAttTopic(ctx, att, st, tt.topic)
			require.Equal(t, tt.want, res)
			if tt.want == pubsub.ValidationAccept {
				require.NoError(t, err)
			}
		})
	}
}

func TestService_validateUnaggregatedAttTopic_PreviousForkAttestationOnCurrentTopic(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.FuluForkEpoch = 0
	cfg.GloasForkEpoch = 1
	params.OverrideBeaconConfig(cfg)

	ctx := t.Context()
	p := p2ptest.NewTestP2P(t)
	s := &Service{cfg: &config{p2p: p, clock: startup.NewClock(time.Now(), [32]byte{}, startup.WithSlotAsNow(cfg.SlotsPerEpoch))}}

	st, _ := util.DeterministicGenesisState(t, 64)
	require.NoError(t, st.SetSlot(1))

	att := &ethpb.Attestation{
		AggregationBits: bitfield.Bitlist{0b101},
		Data: &ethpb.AttestationData{
			Slot:           1,
			CommitteeIndex: 0,
			Target:         &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
			Source:         &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
		},
	}
	valCount, err := helpers.ActiveValidatorCount(ctx, st, 0)
	require.NoError(t, err)
	subnet := helpers.ComputeSubnetForAttestation(valCount, att)
	gloasDigest := params.ForkDigest(1)
	require.NotEqual(t, params.ForkDigest(0), gloasDigest)
	topic := fmt.Sprintf(p2p.AttestationSubnetTopicFormat, gloasDigest, subnet) + p.Encoding().ProtocolSuffix()

	res, err := s.validateUnaggregatedAttTopic(ctx, att, st, topic)
	require.NoError(t, err)
	require.Equal(t, pubsub.ValidationAccept, res)
}

func TestService_validateCommitteeIndexBeaconAttestation_UnknownBlockRecordsSender(t *testing.T) {
	p := p2ptest.NewTestP2P(t)
	db := dbtest.SetupDB(t)
	chain := &mockChain.ChainService{
		Genesis:         time.Now().Add(-time.Duration(params.BeaconConfig().SecondsPerSlot) * time.Second),
		ValidatorsRoot:  [32]byte{'A'},
		DB:              db,
		ForkchoiceRoots: map[[32]byte]bool{},
	}
	s := &Service{
		cfg: &config{
			initialSync: &mockSync.Sync{IsSyncing: false},
			p2p:         p,
			beaconDB:    db,
			chain:       chain,
			clock:       startup.NewClock(chain.Genesis, chain.ValidatorsRoot),
		},
		blkRootToPendingAtts: make(map[[32]byte][]any),
	}
	s.initCaches()

	root := [32]byte{'B'}
	att := &ethpb.Attestation{
		AggregationBits: bitfield.Bitlist{0b101},
		Data: &ethpb.AttestationData{
			Slot:            1,
			BeaconBlockRoot: root[:],
			Source:          &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
			Target:          &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
		},
		Signature: make([]byte, fieldparams.BLSSignatureLength),
	}
	buf := new(bytes.Buffer)
	_, err := p.Encoding().EncodeGossip(buf, att)
	require.NoError(t, err)
	topic := fmt.Sprintf("/eth2/%x/beacon_attestation_1", s.currentForkDigest()) + p.Encoding().ProtocolSuffix()
	msg := &pubsub.Message{Message: &pubsubpb.Message{Data: buf.Bytes(), Topic: &topic}}

	sender := peer.ID("sender")
	res, err := s.validateCommitteeIndexBeaconAttestation(t.Context(), sender, msg)
	require.NoError(t, err)
	require.Equal(t, pubsub.ValidationIgnore, res)
	require.Equal(t, 1, len(s.blkRootToPendingAtts[root]))
	require.DeepEqual(t, map[peer.ID]bool{sender: true}, s.pendingAttSenders[root])
}

func TestService_validateCommitteeIndexBeaconAttestation_UnknownBlockKnownTarget(t *testing.T) {
	for _, validSig := range []bool{true, false} {
		t.Run(fmt.Sprintf("valid signature %v", validSig), func(t *testing.T) {
			helpers.ClearCache()
			p := p2ptest.NewTestP2P(t)
			sender := p2ptest.NewTestP2P(t)
			p.Connect(sender)
			requested := blocksByRootRecorder(sender)

			db := dbtest.SetupDB(t)
			blk := util.NewBeaconBlock()
			blk.Block.Slot = 1
			util.SaveBlock(t, t.Context(), db, blk)
			targetRoot, err := blk.Block.HashTreeRoot()
			require.NoError(t, err)
			st, keys := util.DeterministicGenesisState(t, 64)
			require.NoError(t, st.SetSlot(1))
			require.NoError(t, db.SaveState(t.Context(), st, targetRoot))

			chain := &mockChain.ChainService{
				Genesis:             time.Now().Add(-time.Duration(params.BeaconConfig().SecondsPerSlot) * time.Second),
				ValidatorsRoot:      [32]byte{'A'},
				DB:                  db,
				State:               st,
				FinalizedCheckPoint: &ethpb.Checkpoint{},
				ForkchoiceRoots:     map[[32]byte]bool{targetRoot: true},
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			s := &Service{
				ctx: ctx,
				cfg: &config{
					initialSync:         &mockSync.Sync{IsSyncing: false},
					p2p:                 p,
					beaconDB:            db,
					chain:               chain,
					clock:               startup.NewClock(chain.Genesis, chain.ValidatorsRoot),
					attestationNotifier: (&mockChain.ChainService{}).OperationNotifier(),
				},
				blkRootToPendingAtts:             make(map[[32]byte][]any),
				seenPendingBlocks:                make(map[[32]byte]parentLink),
				seenUnAggregatedAttestationCache: lruwrpr.New(10),
				signatureChan:                    make(chan *signatureVerifier, verifierLimit),
			}
			s.initCaches()
			go s.verifierRoutine()

			unknownRoot := [32]byte{'U'}
			att := &ethpb.Attestation{
				AggregationBits: bitfield.Bitlist{0b101},
				Data: &ethpb.AttestationData{
					BeaconBlockRoot: unknownRoot[:],
					Slot:            1,
					Target:          &ethpb.Checkpoint{Epoch: 0, Root: targetRoot[:]},
					Source:          &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
				},
			}
			com, err := helpers.BeaconCommitteeFromState(t.Context(), st, 1, 0)
			require.NoError(t, err)
			domain, err := signing.Domain(st.Fork(), 0, params.BeaconConfig().DomainBeaconAttester, st.GenesisValidatorsRoot())
			require.NoError(t, err)
			signingRoot, err := signing.ComputeSigningRoot(att.Data, domain)
			require.NoError(t, err)
			signer := keys[com[0]]
			if !validSig {
				signer = keys[com[1]]
			}
			att.Signature = signer.Sign(signingRoot[:]).Marshal()

			buf := new(bytes.Buffer)
			_, err = p.Encoding().EncodeGossip(buf, att)
			require.NoError(t, err)
			topic := fmt.Sprintf("/eth2/%x/beacon_attestation_1", s.currentForkDigest()) + p.Encoding().ProtocolSuffix()
			msg := &pubsub.Message{Message: &pubsubpb.Message{Data: buf.Bytes(), Topic: &topic}}

			res, err := s.validateCommitteeIndexBeaconAttestation(ctx, sender.PeerID(), msg)
			if !validSig {
				require.NotNil(t, err)
				require.Equal(t, pubsub.ValidationReject, res)
				require.Equal(t, 0, len(s.blkRootToPendingAtts[unknownRoot]))
				select {
				case got := <-requested:
					t.Fatalf("block %#x was requested for an invalid attestation", got)
				case <-time.After(200 * time.Millisecond):
				}
				return
			}
			require.NoError(t, err)
			require.Equal(t, pubsub.ValidationIgnore, res)
			require.Equal(t, 1, len(s.blkRootToPendingAtts[unknownRoot]))
			select {
			case got := <-requested:
				require.Equal(t, unknownRoot, got)
			case <-time.After(5 * time.Second):
				t.Fatal("block was not requested from the sender")
			}
		})
	}
}

func Test_validateCommitteeIndexAndCount_GloasUnknownBlock(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)

	bs, _ := util.DeterministicGenesisState(t, 64)
	s := &Service{cfg: &config{chain: &mockChain.ChainService{RecentBlockSlotErr: errors.New("unknown block")}}}
	att := &ethpb.SingleAttestation{Data: &ethpb.AttestationData{Slot: 1, CommitteeIndex: 1}}

	_, _, res, err := s.validateCommitteeIndexAndCount(t.Context(), att, bs)
	require.NoError(t, err)
	require.Equal(t, pubsub.ValidationAccept, res)

	att.Data.CommitteeIndex = 2
	_, _, res, err = s.validateCommitteeIndexAndCount(t.Context(), att, bs)
	require.ErrorIs(t, err, errGloasCommitteeIndex)
	require.Equal(t, pubsub.ValidationReject, res)
}

func Test_validateGloasCommitteeIndexForKnownBlock(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 1
	params.OverrideBeaconConfig(cfg)

	gloasSlot := cfg.SlotsPerEpoch
	s := &Service{
		cfg:             &config{chain: &mockChain.ChainService{BlockSlot: gloasSlot}},
		badPayloadCache: lruwrpr.New(10),
	}
	data := func(slot primitives.Slot) *ethpb.AttestationData {
		return &ethpb.AttestationData{Slot: slot, CommitteeIndex: 1, BeaconBlockRoot: make([]byte, fieldparams.RootLength)}
	}

	res, err := s.validateGloasCommitteeIndexForKnownBlock(&ethpb.SingleAttestation{Data: data(gloasSlot - 1)})
	require.NoError(t, err)
	require.Equal(t, pubsub.ValidationAccept, res)

	res, err = s.validateGloasCommitteeIndexForKnownBlock(&ethpb.Attestation{Data: data(gloasSlot)})
	require.NoError(t, err)
	require.Equal(t, pubsub.ValidationAccept, res)

	res, err = s.validateGloasCommitteeIndexForKnownBlock(&ethpb.SingleAttestation{Data: data(gloasSlot)})
	require.ErrorContains(t, "same slot attestations must use committee index 0", err)
	require.Equal(t, pubsub.ValidationReject, res)
}

func TestService_validateCommitteeIndexBeaconAttestation_GloasPayloadPresentVoteForUnknownBlock(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = cfg.FuluForkEpoch + 4096*2
	params.OverrideBeaconConfig(cfg)
	params.BeaconConfig().InitializeForkSchedule()
	helpers.ClearCache()

	p := p2ptest.NewTestP2P(t)
	sender := p2ptest.NewTestP2P(t)
	p.Connect(sender)
	requested := blocksByRootRecorder(sender)

	currentSlot := 1 + primitives.Slot(cfg.GloasForkEpoch)*cfg.SlotsPerEpoch
	db := dbtest.SetupDB(t)
	blk := util.NewBeaconBlock()
	blk.Block.Slot = currentSlot
	util.SaveBlock(t, t.Context(), db, blk)
	targetRoot, err := blk.Block.HashTreeRoot()
	require.NoError(t, err)
	st, keys := util.DeterministicGenesisState(t, 64)
	require.NoError(t, st.SetSlot(currentSlot))
	require.NoError(t, db.SaveState(t.Context(), st, targetRoot))

	chain := &mockChain.ChainService{
		Genesis:             time.Now().Add(-time.Duration(currentSlot) * time.Duration(cfg.SecondsPerSlot) * time.Second),
		ValidatorsRoot:      params.BeaconConfig().GenesisValidatorsRoot,
		DB:                  db,
		State:               st,
		FinalizedCheckPoint: &ethpb.Checkpoint{},
		ForkchoiceRoots:     map[[32]byte]bool{targetRoot: true},
		RecentBlockSlotErr:  errors.New("unknown block"),
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ctxMap, err := ContextByteVersionsForValRoot(chain.ValidatorsRoot)
	require.NoError(t, err)
	s := &Service{
		ctx: ctx,
		cfg: &config{
			initialSync:         &mockSync.Sync{IsSyncing: false},
			p2p:                 p,
			beaconDB:            db,
			chain:               chain,
			clock:               startup.NewClock(chain.Genesis, chain.ValidatorsRoot),
			attestationNotifier: (&mockChain.ChainService{}).OperationNotifier(),
		},
		ctxMap:                           ctxMap,
		blkRootToPendingAtts:             make(map[[32]byte][]any),
		seenPendingBlocks:                make(map[[32]byte]parentLink),
		pendingPayloadEnvelopes:          make(map[[32]byte]map[uint64]*ethpb.SignedExecutionPayloadEnvelope),
		seenUnAggregatedAttestationCache: lruwrpr.New(10),
		signatureChan:                    make(chan *signatureVerifier, verifierLimit),
	}
	require.Equal(t, currentSlot, s.cfg.clock.CurrentSlot())
	s.initCaches()
	go s.verifierRoutine()

	unknownRoot := [32]byte{'U'}
	committee, err := helpers.BeaconCommitteeFromState(ctx, st, currentSlot, 0)
	require.NoError(t, err)
	att := &ethpb.SingleAttestation{
		Data: &ethpb.AttestationData{
			BeaconBlockRoot: unknownRoot[:],
			CommitteeIndex:  1,
			Slot:            currentSlot,
			Target:          &ethpb.Checkpoint{Epoch: slots.ToEpoch(currentSlot), Root: targetRoot[:]},
			Source:          &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
		},
		AttesterIndex: committee[0],
	}
	domain, err := signing.Domain(st.Fork(), att.Data.Target.Epoch, params.BeaconConfig().DomainBeaconAttester, st.GenesisValidatorsRoot())
	require.NoError(t, err)
	signingRoot, err := signing.ComputeSigningRoot(att.Data, domain)
	require.NoError(t, err)
	att.Signature = keys[committee[0]].Sign(signingRoot[:]).Marshal()

	buf := new(bytes.Buffer)
	_, err = p.Encoding().EncodeGossip(buf, att)
	require.NoError(t, err)
	topic := fmt.Sprintf("/eth2/%x/beacon_attestation_1", s.currentForkDigest()) + p.Encoding().ProtocolSuffix()
	msg := &pubsub.Message{Message: &pubsubpb.Message{Data: buf.Bytes(), Topic: &topic}}

	res, err := s.validateCommitteeIndexBeaconAttestation(ctx, sender.PeerID(), msg)
	require.NoError(t, err)
	require.Equal(t, pubsub.ValidationIgnore, res)
	require.Equal(t, 1, len(s.blkRootToPendingAtts[unknownRoot]))
	select {
	case got := <-requested:
		require.Equal(t, unknownRoot, got)
	case <-time.After(5 * time.Second):
		t.Fatal("block was not requested from the sender")
	}
}

func TestService_validateCommitteeIndexBeaconAttestation_ElectraNonZeroIndexUnknownBlock(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	params.BeaconConfig().InitializeForkSchedule()

	p := p2ptest.NewTestP2P(t)
	db := dbtest.SetupDB(t)
	currentSlot := 1 + (primitives.Slot(params.BeaconConfig().ElectraForkEpoch) * params.BeaconConfig().SlotsPerEpoch)
	genesisOffset := time.Duration(currentSlot) * time.Duration(params.BeaconConfig().SecondsPerSlot) * time.Second
	chain := &mockChain.ChainService{
		Genesis:        time.Now().Add(-1 * genesisOffset),
		ValidatorsRoot: params.BeaconConfig().GenesisValidatorsRoot,
		DB:             db,
	}
	s := &Service{
		cfg: &config{
			initialSync: &mockSync.Sync{IsSyncing: false},
			p2p:         p,
			beaconDB:    db,
			chain:       chain,
			clock:       startup.NewClock(chain.Genesis, chain.ValidatorsRoot),
		},
		blkRootToPendingAtts: make(map[[32]byte][]any),
	}
	s.initCaches()

	// The voted block is unknown, and data.index is not 0.
	root := [32]byte{'B'}
	att := &ethpb.SingleAttestation{
		Data: &ethpb.AttestationData{
			BeaconBlockRoot: root[:],
			CommitteeIndex:  1,
			Slot:            s.cfg.clock.CurrentSlot(),
			Target: &ethpb.Checkpoint{
				Epoch: s.cfg.clock.CurrentEpoch(),
				Root:  root[:],
			},
			Source: &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
		},
		Signature: make([]byte, fieldparams.BLSSignatureLength),
	}
	buf := new(bytes.Buffer)
	_, err := p.Encoding().EncodeGossip(buf, att)
	require.NoError(t, err)
	topic := fmt.Sprintf("/eth2/%x/beacon_attestation_1", s.currentForkDigest()) + p.Encoding().ProtocolSuffix()
	msg := &pubsub.Message{Message: &pubsubpb.Message{Data: buf.Bytes(), Topic: &topic}}

	res, err := s.validateCommitteeIndexBeaconAttestation(t.Context(), "sender", msg)
	require.ErrorContains(t, "attestation data's committee index must be 0", err)
	require.Equal(t, pubsub.ValidationReject, res)
	require.Equal(t, 0, len(s.blkRootToPendingAtts[root]))
}
