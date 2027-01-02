package payloadattestation

import (
	"bytes"
	"testing"

	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

func TestNewReadOnly(t *testing.T) {
	data := &ethpb.PayloadAttestationData{BeaconBlockRoot: bytes.Repeat([]byte{0x11}, 32), Slot: 7, PayloadPresent: true, BlobDataAvailable: true}
	sig := bytes.Repeat([]byte{0x22}, fieldparams.BLSSignatureLength)

	_, err := NewReadOnly(nil)
	require.ErrorIs(t, err, errNilPayloadAttMessage)
	_, err = NewReadOnly(&ethpb.PayloadAttestationMessage{Signature: sig})
	require.ErrorIs(t, err, errNilPayloadAttData)
	_, err = NewReadOnly(&ethpb.PayloadAttestationMessage{Data: data})
	require.ErrorIs(t, err, errNilPayloadAttSignature)

	msg := &ethpb.PayloadAttestationMessage{ValidatorIndex: 3, Data: data, Signature: sig}
	ro, err := NewReadOnly(msg)
	require.NoError(t, err)
	require.Equal(t, Message(msg), ro.Message())
	require.Equal(t, [96]byte(sig), ro.Signature())
	require.Equal(t, 0, len(ro.XMSSSignature()))
}

func TestNewReadOnlyIzar(t *testing.T) {
	data := &ethpb.PayloadAttestationData{BeaconBlockRoot: bytes.Repeat([]byte{0x11}, 32), Slot: 7, PayloadPresent: true, BlobDataAvailable: true}
	sig := bytes.Repeat([]byte{0x22}, fieldparams.XMSSSignatureLength)

	_, err := NewReadOnlyIzar(nil)
	require.ErrorIs(t, err, errNilPayloadAttMessage)
	_, err = NewReadOnlyIzar(&ethpb.PayloadAttestationMessageIzar{Signature: sig})
	require.ErrorIs(t, err, errNilPayloadAttData)
	_, err = NewReadOnlyIzar(&ethpb.PayloadAttestationMessageIzar{Data: data})
	require.ErrorIs(t, err, errNilPayloadAttSignature)

	msg := &ethpb.PayloadAttestationMessageIzar{ValidatorIndex: 3, Data: data, Signature: sig}
	ro, err := NewReadOnlyIzar(msg)
	require.NoError(t, err)
	require.Equal(t, Message(msg), ro.Message())
	require.DeepEqual(t, sig, ro.XMSSSignature())
	require.Equal(t, msg.ValidatorIndex, ro.ValidatorIndex())
	require.Equal(t, data.Slot, ro.Slot())
	require.Equal(t, [32]byte(data.BeaconBlockRoot), ro.BeaconBlockRoot())
	require.Equal(t, true, ro.PayloadPresent())
	require.Equal(t, true, ro.BlobDataAvailable())

	domain := bytes.Repeat([]byte{0x05}, 32)
	want, err := NewReadOnly(&ethpb.PayloadAttestationMessage{Data: data, Signature: sig[:fieldparams.BLSSignatureLength]})
	require.NoError(t, err)
	wantRoot, err := want.SigningRoot(domain)
	require.NoError(t, err)
	gotRoot, err := ro.SigningRoot(domain)
	require.NoError(t, err)
	require.Equal(t, wantRoot, gotRoot)
}
