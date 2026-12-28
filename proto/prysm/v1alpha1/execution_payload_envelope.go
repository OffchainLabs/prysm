package eth

import (
	"fmt"

	"github.com/OffchainLabs/methodical-ssz/ssz"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
)

const (
	envelopeFixedSize        = 80
	blindedEnvelopeFixedSize = 148
	hezeRequestsFixedSize    = 28
)

var activeFieldsExecutionPayloadEnvelope = []byte{0b00011111}

type envelopeRequests interface {
	SizeSSZ() int
	MarshalSSZTo([]byte) ([]byte, error)
	HashTreeRootWith(*ssz.Hasher) error
}

func pickEnvelopeRequests(gloas **enginev1.ExecutionRequestsGloas, heze *enginev1.ExecutionRequestsHeze) envelopeRequests {
	if heze != nil {
		return heze
	}
	if *gloas == nil {
		*gloas = new(enginev1.ExecutionRequestsGloas)
	}
	return *gloas
}

// Heze requests carry seven offsets and Gloas requests five, so the first offset tells them apart.
func unmarshalEnvelopeRequests(buf []byte) (*enginev1.ExecutionRequestsGloas, *enginev1.ExecutionRequestsHeze, error) {
	if len(buf) >= 4 && ssz.ReadOffset(buf[0:4]) == hezeRequestsFixedSize {
		heze := new(enginev1.ExecutionRequestsHeze)
		if err := heze.UnmarshalSSZ(buf); err != nil {
			return nil, nil, fmt.Errorf("ExecutionRequestsHeze: %w", err)
		}
		return nil, heze, nil
	}
	gloas := new(enginev1.ExecutionRequestsGloas)
	if err := gloas.UnmarshalSSZ(buf); err != nil {
		return nil, nil, fmt.Errorf("ExecutionRequests: %w", err)
	}
	return gloas, nil, nil
}

func (c *ExecutionPayloadEnvelope) Version() int {
	if c.ExecutionRequestsHeze != nil {
		return version.Heze
	}
	return version.Gloas
}

func (c *BlindedExecutionPayloadEnvelope) Version() int {
	if c.ExecutionRequestsHeze != nil {
		return version.Heze
	}
	return version.Gloas
}

func (c *ExecutionPayloadEnvelope) requests() envelopeRequests {
	return pickEnvelopeRequests(&c.ExecutionRequests, c.ExecutionRequestsHeze)
}

func (c *ExecutionPayloadEnvelope) SizeSSZ() int {
	if c.Payload == nil {
		c.Payload = new(enginev1.ExecutionPayloadGloas)
	}
	return envelopeFixedSize + c.Payload.SizeSSZ() + c.requests().SizeSSZ()
}

func (c *ExecutionPayloadEnvelope) MarshalSSZ() ([]byte, error) {
	buf := make([]byte, c.SizeSSZ())
	return c.MarshalSSZTo(buf[:0])
}

func (c *ExecutionPayloadEnvelope) MarshalSSZTo(dst []byte) ([]byte, error) {
	var err error
	if c.Payload == nil {
		c.Payload = new(enginev1.ExecutionPayloadGloas)
	}
	reqs := c.requests()
	dst = ssz.WriteOffset(dst, envelopeFixedSize)
	dst = ssz.WriteOffset(dst, envelopeFixedSize+c.Payload.SizeSSZ())
	if dst, err = c.BuilderIndex.MarshalSSZTo(dst); err != nil {
		return nil, fmt.Errorf("BuilderIndex: %w", err)
	}
	if len(c.BeaconBlockRoot) != 32 || len(c.ParentBeaconBlockRoot) != 32 {
		return nil, ssz.ErrBytesLength
	}
	dst = append(dst, c.BeaconBlockRoot...)
	dst = append(dst, c.ParentBeaconBlockRoot...)
	if dst, err = c.Payload.MarshalSSZTo(dst); err != nil {
		return nil, fmt.Errorf("Payload: %w", err)
	}
	if dst, err = reqs.MarshalSSZTo(dst); err != nil {
		return nil, fmt.Errorf("ExecutionRequests: %w", err)
	}
	return dst, nil
}

func (c *ExecutionPayloadEnvelope) UnmarshalSSZ(buf []byte) error {
	size := uint64(len(buf))
	if size < envelopeFixedSize {
		return ssz.ErrSize
	}
	payloadOffset := ssz.ReadOffset(buf[0:4])
	if payloadOffset != envelopeFixedSize {
		return ssz.ErrInvalidVariableOffset
	}
	requestsOffset := ssz.ReadOffset(buf[4:8])
	if requestsOffset > size || requestsOffset < payloadOffset {
		return ssz.ErrOffset
	}
	c.Payload = new(enginev1.ExecutionPayloadGloas)
	if err := c.Payload.UnmarshalSSZ(buf[payloadOffset:requestsOffset]); err != nil {
		return fmt.Errorf("Payload: %w", err)
	}
	var err error
	if c.ExecutionRequests, c.ExecutionRequestsHeze, err = unmarshalEnvelopeRequests(buf[requestsOffset:]); err != nil {
		return err
	}
	if err := c.BuilderIndex.UnmarshalSSZ(buf[8:16]); err != nil {
		return fmt.Errorf("BuilderIndex: %w", err)
	}
	c.BeaconBlockRoot = append(make([]byte, 0, 32), buf[16:48]...)
	c.ParentBeaconBlockRoot = append(make([]byte, 0, 32), buf[48:80]...)
	return nil
}

func (c *ExecutionPayloadEnvelope) HashTreeRoot() ([32]byte, error) {
	hh := ssz.DefaultHasherPool.Get()
	if err := c.HashTreeRootWith(hh); err != nil {
		ssz.DefaultHasherPool.Put(hh)
		return [32]byte{}, err
	}
	root, err := hh.HashRoot()
	ssz.DefaultHasherPool.Put(hh)
	return root, err
}

func (c *ExecutionPayloadEnvelope) HashTreeRootWith(hh *ssz.Hasher) error {
	indx := hh.Index()
	if err := c.Payload.HashTreeRootWith(hh); err != nil {
		return fmt.Errorf("Payload: %w", err)
	}
	if err := c.requests().HashTreeRootWith(hh); err != nil {
		return fmt.Errorf("ExecutionRequests: %w", err)
	}
	if err := c.BuilderIndex.HashTreeRootWith(hh); err != nil {
		return fmt.Errorf("BuilderIndex: %w", err)
	}
	if len(c.BeaconBlockRoot) != 32 || len(c.ParentBeaconBlockRoot) != 32 {
		return ssz.ErrBytesLength
	}
	hh.PutBytes(c.BeaconBlockRoot)
	hh.PutBytes(c.ParentBeaconBlockRoot)
	hh.MerkleizeProgressiveWithActiveFields(indx, activeFieldsExecutionPayloadEnvelope)
	return nil
}

func (c *BlindedExecutionPayloadEnvelope) requests() envelopeRequests {
	return pickEnvelopeRequests(&c.ExecutionRequests, c.ExecutionRequestsHeze)
}

func (c *BlindedExecutionPayloadEnvelope) SizeSSZ() int {
	return blindedEnvelopeFixedSize + c.requests().SizeSSZ()
}

func (c *BlindedExecutionPayloadEnvelope) MarshalSSZ() ([]byte, error) {
	buf := make([]byte, c.SizeSSZ())
	return c.MarshalSSZTo(buf[:0])
}

func (c *BlindedExecutionPayloadEnvelope) MarshalSSZTo(dst []byte) ([]byte, error) {
	var err error
	if len(c.BlockHash) != 32 || len(c.BeaconBlockRoot) != 32 || len(c.ParentBlockHash) != 32 || len(c.ParentBeaconBlockRoot) != 32 {
		return nil, ssz.ErrBytesLength
	}
	dst = append(dst, c.BlockHash...)
	dst = ssz.WriteOffset(dst, blindedEnvelopeFixedSize)
	if dst, err = c.BuilderIndex.MarshalSSZTo(dst); err != nil {
		return nil, fmt.Errorf("BuilderIndex: %w", err)
	}
	dst = append(dst, c.BeaconBlockRoot...)
	if dst, err = c.Slot.MarshalSSZTo(dst); err != nil {
		return nil, fmt.Errorf("Slot: %w", err)
	}
	dst = append(dst, c.ParentBlockHash...)
	dst = append(dst, c.ParentBeaconBlockRoot...)
	if dst, err = c.requests().MarshalSSZTo(dst); err != nil {
		return nil, fmt.Errorf("ExecutionRequests: %w", err)
	}
	return dst, nil
}

func (c *BlindedExecutionPayloadEnvelope) UnmarshalSSZ(buf []byte) error {
	if len(buf) < blindedEnvelopeFixedSize {
		return ssz.ErrSize
	}
	if ssz.ReadOffset(buf[32:36]) != blindedEnvelopeFixedSize {
		return ssz.ErrInvalidVariableOffset
	}
	var err error
	if c.ExecutionRequests, c.ExecutionRequestsHeze, err = unmarshalEnvelopeRequests(buf[blindedEnvelopeFixedSize:]); err != nil {
		return err
	}
	c.BlockHash = append(make([]byte, 0, 32), buf[0:32]...)
	if err := c.BuilderIndex.UnmarshalSSZ(buf[36:44]); err != nil {
		return fmt.Errorf("BuilderIndex: %w", err)
	}
	c.BeaconBlockRoot = append(make([]byte, 0, 32), buf[44:76]...)
	if err := c.Slot.UnmarshalSSZ(buf[76:84]); err != nil {
		return fmt.Errorf("Slot: %w", err)
	}
	c.ParentBlockHash = append(make([]byte, 0, 32), buf[84:116]...)
	c.ParentBeaconBlockRoot = append(make([]byte, 0, 32), buf[116:148]...)
	return nil
}

func (c *BlindedExecutionPayloadEnvelope) HashTreeRoot() ([32]byte, error) {
	hh := ssz.DefaultHasherPool.Get()
	if err := c.HashTreeRootWith(hh); err != nil {
		ssz.DefaultHasherPool.Put(hh)
		return [32]byte{}, err
	}
	root, err := hh.HashRoot()
	ssz.DefaultHasherPool.Put(hh)
	return root, err
}

func (c *BlindedExecutionPayloadEnvelope) HashTreeRootWith(hh *ssz.Hasher) error {
	indx := hh.Index()
	if len(c.BlockHash) != 32 || len(c.BeaconBlockRoot) != 32 || len(c.ParentBlockHash) != 32 || len(c.ParentBeaconBlockRoot) != 32 {
		return ssz.ErrBytesLength
	}
	hh.PutBytes(c.BlockHash)
	if err := c.requests().HashTreeRootWith(hh); err != nil {
		return fmt.Errorf("ExecutionRequests: %w", err)
	}
	if err := c.BuilderIndex.HashTreeRootWith(hh); err != nil {
		return fmt.Errorf("BuilderIndex: %w", err)
	}
	hh.PutBytes(c.BeaconBlockRoot)
	if err := c.Slot.HashTreeRootWith(hh); err != nil {
		return fmt.Errorf("Slot: %w", err)
	}
	hh.PutBytes(c.ParentBlockHash)
	hh.PutBytes(c.ParentBeaconBlockRoot)
	hh.Merkleize(indx)
	return nil
}
