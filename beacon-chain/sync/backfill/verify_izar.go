package backfill

import (
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/izar"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/crypto/xmss"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/pkg/errors"
)

// Blocks from before Izar were signed with BLS keys an Izar origin state no longer holds, the parent root chain binds them.
func (vr verifier) verifyIzar(b blocks.ROBlock) error {
	epoch := slots.ToEpoch(b.Block().Slot())
	if epoch < params.BeaconConfig().IzarForkEpoch {
		return nil
	}
	pidx := b.Block().ProposerIndex()
	if pidx > vr.maxVal {
		return errProposerIndexTooHigh
	}
	dom, err := vr.domain.forEpoch(epoch)
	if err != nil {
		return err
	}
	if err := izar.VerifySigningRoot(vr.keys[pidx], b.Root(), dom, b.XMSSSignature()); err != nil {
		return errors.Wrap(errBatchSignatureFailed, err.Error())
	}
	return nil
}

// Spec: verify_backfilled_execution_payload_envelope_signature
func (v *envelopeVerifier) verifyIzar(env interfaces.ROSignedExecutionPayloadEnvelope, exp *envelopeExpectation) error {
	if exp.xmssPubkey == nil {
		return nil
	}
	dom, err := v.domain.forEpoch(slots.ToEpoch(exp.block.Block().Slot()))
	if err != nil {
		return err
	}
	root, err := env.SigningRoot(dom)
	if err != nil {
		return err
	}
	return xmss.Verify(exp.xmssPubkey, root, env.XMSSSignature())
}
