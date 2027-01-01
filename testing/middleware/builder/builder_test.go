package builder

import (
	"bytes"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/OffchainLabs/prysm/v7/api"
	builderClient "github.com/OffchainLabs/prysm/v7/api/client/builder"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	v1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	eth "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/ethereum/go-ethereum/beacon/engine"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	gethRPC "github.com/ethereum/go-ethereum/rpc"
)

type testEngineService struct {
	envelope *engine.ExecutionPayloadEnvelope
}

func (s *testEngineService) GetPayloadV5(v1.PayloadIDBytes) (*engine.ExecutionPayloadEnvelope, error) {
	return s.envelope, nil
}

func TestGetHeader(t *testing.T) {
	for _, encoding := range []string{api.JsonMediaType, api.OctetStreamMediaType} {
		t.Run(encoding, func(t *testing.T) {
			_, server, _ := payloadTestServer(t, http.StatusOK)
			client, err := builderClient.NewClient(server.URL, clientOptions(encoding)...)
			require.NoError(t, err)

			bid, err := client.GetHeader(t.Context(), 1, [32]byte{1}, [48]byte{2})

			require.NoError(t, err)
			message, err := bid.Message()
			require.NoError(t, err)
			_, ok := message.(builderClient.BidElectra)
			require.Equal(t, true, ok)
			header, err := message.Header()
			require.NoError(t, err)
			require.Equal(t, "prysm-builder", string(header.ExtraData()))
		})
	}
}

func clientOptions(accept string) []builderClient.ClientOpt {
	if accept == api.OctetStreamMediaType {
		return []builderClient.ClientOpt{builderClient.WithSSZ()}
	}
	return nil
}

// payloadTestServer serves a builder that has a payload with one blob. The returned channel gets
// every block that the builder publishes to its beacon node, which answers with publishStatus.
func payloadTestServer(t *testing.T, publishStatus int) (*Builder, *httptest.Server, chan *eth.SignedBeaconBlockContentsFulu) {
	t.Helper()
	config := params.BeaconConfig().Copy()
	params.SetActiveTestCleanup(t, config)
	params.SetGenesisFork(t, config, version.Fulu)
	zero := uint64(0)
	rpcServer := gethRPC.NewServer()
	require.NoError(t, rpcServer.RegisterName("engine", &testEngineService{envelope: &engine.ExecutionPayloadEnvelope{
		ExecutionPayload: &engine.ExecutableData{
			LogsBloom:     make([]byte, 256),
			Number:        1,
			GasLimit:      30_000_000,
			Timestamp:     1,
			ExtraData:     []byte{7},
			BaseFeePerGas: big.NewInt(1),
			Transactions:  [][]byte{},
			BlobGasUsed:   &zero,
			ExcessBlobGas: &zero,
		},
		BlockValue: big.NewInt(1),
		BlobsBundle: &engine.BlobsBundle{
			Commitments: []hexutil.Bytes{bytes.Repeat([]byte{1}, 48)},
			Proofs:      []hexutil.Bytes{bytes.Repeat([]byte{2}, 48)},
			Blobs:       []hexutil.Bytes{bytes.Repeat([]byte{3}, 131072)},
		},
	}}))
	t.Cleanup(rpcServer.Stop)

	published := make(chan *eth.SignedBeaconBlockContentsFulu, 1)
	beaconNode := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, err := io.ReadAll(req.Body)
		contents := &eth.SignedBeaconBlockContentsFulu{}
		if err != nil || req.URL.Path != publishPath || req.Header.Get(api.VersionHeader) != "fulu" || contents.UnmarshalSSZ(body) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		published <- contents
		w.WriteHeader(publishStatus)
	}))
	t.Cleanup(beaconNode.Close)

	builder, err := New(WithDestinationAddress("http://127.0.0.1"), WithBeaconNodeURL(beaconNode.URL))
	require.NoError(t, err)
	builder.currId = &v1.PayloadIDBytes{1}
	builder.prevBeaconRoot = common.Hash{9}.Bytes()
	builder.execClient = gethRPC.DialInProc(rpcServer)
	server := httptest.NewServer(builder)
	t.Cleanup(server.Close)
	return builder, server, published
}

func TestRegisterValidators(t *testing.T) {
	registrations := validRegistrations()

	t.Run("accepts two JSON registrations", func(t *testing.T) {
		builder, server := registrationTestServer(t)
		client, err := builderClient.NewClient(server.URL)
		require.NoError(t, err)

		err = client.RegisterValidator(t.Context(), registrations)

		require.NoError(t, err)
		assertRegistrations(t, builder, registrations)
		t.Logf("endpoint=%s encoding=json status=%d map_size=%d", registerPath, http.StatusOK, len(builder.validatorMap))
	})

	t.Run("accepts two concatenated SSZ registrations", func(t *testing.T) {
		builder, server := registrationTestServer(t)
		client, err := builderClient.NewClient(server.URL, builderClient.WithSSZ())
		require.NoError(t, err)

		err = client.RegisterValidator(t.Context(), registrations)

		require.NoError(t, err)
		assertRegistrations(t, builder, registrations)
		t.Logf("endpoint=%s encoding=ssz status=%d map_size=%d", registerPath, http.StatusOK, len(builder.validatorMap))
	})
}

func registrationTestServer(t *testing.T) (*Builder, *httptest.Server) {
	t.Helper()
	builder := &Builder{validatorMap: make(map[string]*eth.ValidatorRegistrationV1)}
	mux := http.NewServeMux()
	mux.HandleFunc(http.MethodPost+" "+registerPath, builder.registerValidators)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return builder, server
}

func validRegistrations() []*eth.SignedValidatorRegistrationV1 {
	return []*eth.SignedValidatorRegistrationV1{
		validRegistration(0x41),
		validRegistration(0x42),
	}
}

func validRegistration(pubkeyByte byte) *eth.SignedValidatorRegistrationV1 {
	return &eth.SignedValidatorRegistrationV1{
		Message: &eth.ValidatorRegistrationV1{
			FeeRecipient: bytes.Repeat([]byte{0x24}, 20),
			GasLimit:     30_000_000,
			Timestamp:    1,
			Pubkey:       bytes.Repeat([]byte{pubkeyByte}, 48),
		},
		Signature: bytes.Repeat([]byte{0x11}, 96),
	}
}

func assertRegistrations(t *testing.T, builder *Builder, registrations []*eth.SignedValidatorRegistrationV1) {
	t.Helper()
	require.Equal(t, len(registrations), len(builder.validatorMap))
	for _, registration := range registrations {
		require.DeepEqual(t, registration.Message, builder.validatorMap[hexutil.Encode(registration.Message.Pubkey)])
	}
}

func TestHandleBlindedBlock(t *testing.T) {
	// The blinded block has the header that the builder returned.
	blindedBlockFromHeader := func(t *testing.T, client *builderClient.Client) *eth.SignedBlindedBeaconBlockFulu {
		bid, err := client.GetHeader(t.Context(), 1, [32]byte{1}, [48]byte{2})
		require.NoError(t, err)
		message, err := bid.Message()
		require.NoError(t, err)
		header, err := message.Header()
		require.NoError(t, err)
		pb, ok := header.Proto().(*v1.ExecutionPayloadHeaderDeneb)
		require.Equal(t, true, ok)
		block := util.NewBlindedBeaconBlockFulu()
		block.Message.Body.ExecutionPayloadHeader = pb
		return block
	}

	for _, encoding := range []string{api.JsonMediaType, api.OctetStreamMediaType} {
		t.Run("publishes the full block "+encoding, func(t *testing.T) {
			builder, server, published := payloadTestServer(t, http.StatusOK)
			client, err := builderClient.NewClient(server.URL, clientOptions(encoding)...)
			require.NoError(t, err)
			block := blindedBlock(t, blindedBlockFromHeader(t, client))
			want, err := block.Block().HashTreeRoot()
			require.NoError(t, err)

			require.NoError(t, client.SubmitBlindedBlockPostFulu(t.Context(), block))

			require.Equal(t, 1, len(published))
			contents := <-published
			got, err := contents.Block.Block.HashTreeRoot()
			require.NoError(t, err)
			require.Equal(t, want, got)
			require.DeepEqual(t, builder.blobBundle.Blobs, contents.Blobs)
			require.DeepEqual(t, builder.blobBundle.Proofs, contents.KzgProofs)
		})
	}

	t.Run("rejects a block with another payload", func(t *testing.T) {
		_, server, published := payloadTestServer(t, http.StatusOK)
		client, err := builderClient.NewClient(server.URL)
		require.NoError(t, err)
		block := blindedBlockFromHeader(t, client)
		block.Message.Body.ExecutionPayloadHeader.GasUsed++

		require.NotNil(t, client.SubmitBlindedBlockPostFulu(t.Context(), blindedBlock(t, block)))
		require.Equal(t, 0, len(published))
	})

	t.Run("reports a failed publish", func(t *testing.T) {
		_, server, _ := payloadTestServer(t, http.StatusAccepted)
		client, err := builderClient.NewClient(server.URL)
		require.NoError(t, err)

		require.NotNil(t, client.SubmitBlindedBlockPostFulu(t.Context(), blindedBlock(t, blindedBlockFromHeader(t, client))))
	})
}

func blindedBlock(t *testing.T, proto any) interfaces.ReadOnlySignedBeaconBlock {
	t.Helper()
	block, err := blocks.NewSignedBeaconBlock(proto)
	require.NoError(t, err)
	return block
}
