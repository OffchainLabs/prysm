//go:build !minimal

package eth

import (
	binary "encoding/binary"
	"fmt"
	go_bitfield "github.com/OffchainLabs/go-bitfield"
	ssz "github.com/OffchainLabs/methodical-ssz/ssz"
	v1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
)

func (c *AttestationIzar) SizeSSZ() int {
	size := 144
	size += len(c.AggregationBits)
	size += len(c.Signatures) * 2264
	return size
}

func (c *AttestationIzar) MarshalSSZ() ([]byte, error) {
	buf := make([]byte, c.SizeSSZ())
	return c.MarshalSSZTo(buf[:0])
}

func (c *AttestationIzar) MarshalSSZTo(dst []byte) ([]byte, error) {
	var err error
	offset := 144

	// Field 0: AggregationBits
	dst = ssz.WriteOffset(dst, offset)
	offset += len(c.AggregationBits)

	// Field 1: Data
	if c.Data == nil {
		c.Data = new(AttestationData)
	}
	if dst, err = c.Data.MarshalSSZTo(dst); err != nil {
		return nil, fmt.Errorf("Data: %w", err)
	}

	// Field 2: Signatures
	dst = ssz.WriteOffset(dst, offset)
	offset += len(c.Signatures) * 2264

	// Field 3: CommitteeBits
	if len([]byte(c.CommitteeBits)) != 8 {
		return nil, ssz.ErrBytesLength
	}
	dst = append(dst, []byte(c.CommitteeBits)...)

	// Field 0: AggregationBits
	dst = append(dst, c.AggregationBits...)

	// Field 2: Signatures
	for _, o := range c.Signatures {
		if len(o) != 2264 {
			return nil, ssz.ErrBytesLength
		}
		dst = append(dst, o...)
	}
	return dst, err
}

func (c *AttestationIzar) UnmarshalSSZ(buf []byte) error {
	var err error
	size := uint64(len(buf))
	if size < 144 {
		return ssz.ErrSize
	}

	sszSlice1 := buf[4:132]   // c.Data
	sszSlice3 := buf[136:144] // c.CommitteeBits

	sszVarOffset0 := ssz.ReadOffset(buf[0:4]) // c.AggregationBits
	if sszVarOffset0 != 144 {
		return ssz.ErrInvalidVariableOffset
	}
	if sszVarOffset0 > size {
		return ssz.ErrOffset
	}
	sszVarOffset2 := ssz.ReadOffset(buf[132:136]) // c.Signatures
	if sszVarOffset2 > size || sszVarOffset2 < sszVarOffset0 {
		return ssz.ErrOffset
	}
	sszSlice0 := buf[sszVarOffset0:sszVarOffset2] // c.AggregationBits
	sszSlice2 := buf[sszVarOffset2:]              // c.Signatures

	// Field 0: AggregationBits
	if err = ssz.ValidateBitlist(sszSlice0, 131072); err != nil {
		return fmt.Errorf("AggregationBits: %w", err)
	}
	c.AggregationBits = append([]byte{}, go_bitfield.Bitlist(sszSlice0)...)

	// Field 1: Data
	c.Data = new(AttestationData)
	if err = c.Data.UnmarshalSSZ(sszSlice1); err != nil {
		return fmt.Errorf("Data: %w", err)
	}

	// Field 2: Signatures
	{
		if len(sszSlice2)%2264 != 0 {
			return fmt.Errorf("misaligned bytes: c.Signatures length is %d, which is not a multiple of 2264: %w", len(sszSlice2), ssz.ErrIncorrectListSize)
		}
		numElem := len(sszSlice2) / 2264
		if numElem > 131072 {
			return fmt.Errorf("ssz-max exceeded: c.Signatures has %d elements, ssz-max is 131072: %w", numElem, ssz.ErrListTooBig)
		}
		c.Signatures = make([][]byte, numElem)
		for i := 0; i < numElem; i++ {
			var tmp []byte

			tmpSlice := sszSlice2[i*2264 : (1+i)*2264]
			tmp = make([]byte, 0, 2264)
			tmp = append(tmp, tmpSlice...)
			c.Signatures[i] = tmp
		}
	}

	// Field 3: CommitteeBits
	c.CommitteeBits = make([]byte, 0, 8)
	c.CommitteeBits = append(c.CommitteeBits, go_bitfield.Bitvector64(sszSlice3)...)
	return err
}

func (c *AttestationIzar) HashTreeRoot() ([32]byte, error) {
	return c.ProgressiveHashTreeRoot()
}

func (c *AttestationIzar) HashTreeRootWith(hh *ssz.Hasher) error {
	return c.ProgressiveHashTreeRootWith(hh)
}

var activeFieldsAttestationIzar = []byte{0b00001111}

func (c *AttestationIzar) ProgressiveHashTreeRoot() ([32]byte, error) {
	hh := ssz.DefaultHasherPool.Get()
	if err := c.ProgressiveHashTreeRootWith(hh); err != nil {
		ssz.DefaultHasherPool.Put(hh)
		return [32]byte{}, err
	}
	root, err := hh.HashRoot()
	ssz.DefaultHasherPool.Put(hh)
	return root, err
}

func (c *AttestationIzar) ProgressiveHashTreeRootWith(hh *ssz.Hasher) (err error) {
	indx := hh.Index()
	// Position 0: AggregationBits
	if len(c.AggregationBits) == 0 {
		return ssz.ErrEmptyBitlist
	}
	hh.PutProgressiveBitlist(c.AggregationBits)
	// Position 1: Data
	if err := c.Data.HashTreeRootWith(hh); err != nil {
		return fmt.Errorf("Data: %w", err)
	}
	// Position 2: Signatures
	{
		subIndx := hh.Index()
		for _, o := range c.Signatures {
			if len(o) != 2264 {
				return ssz.ErrBytesLength
			}
			hh.PutBytes(o)
		}
		hh.MerkleizeProgressiveWithMixin(subIndx, uint64(len(c.Signatures)))
	}
	// Position 3: CommitteeBits
	if len([]byte(c.CommitteeBits)) != 8 {
		return ssz.ErrBytesLength
	}
	hh.PutBytes([]byte(c.CommitteeBits))
	hh.MerkleizeProgressiveWithActiveFields(indx, activeFieldsAttestationIzar)
	return nil
}

func (c *AttesterSlashingIzar) SizeSSZ() int {
	size := 8
	if c.Attestation_1 == nil {
		c.Attestation_1 = new(IndexedAttestationIzar)
	}
	size += c.Attestation_1.SizeSSZ()
	if c.Attestation_2 == nil {
		c.Attestation_2 = new(IndexedAttestationIzar)
	}
	size += c.Attestation_2.SizeSSZ()
	return size
}

func (c *AttesterSlashingIzar) MarshalSSZ() ([]byte, error) {
	buf := make([]byte, c.SizeSSZ())
	return c.MarshalSSZTo(buf[:0])
}

func (c *AttesterSlashingIzar) MarshalSSZTo(dst []byte) ([]byte, error) {
	var err error
	offset := 8

	// Field 0: Attestation_1
	if c.Attestation_1 == nil {
		c.Attestation_1 = new(IndexedAttestationIzar)
	}
	dst = ssz.WriteOffset(dst, offset)
	offset += c.Attestation_1.SizeSSZ()

	// Field 1: Attestation_2
	if c.Attestation_2 == nil {
		c.Attestation_2 = new(IndexedAttestationIzar)
	}
	dst = ssz.WriteOffset(dst, offset)
	offset += c.Attestation_2.SizeSSZ()

	// Field 0: Attestation_1
	if dst, err = c.Attestation_1.MarshalSSZTo(dst); err != nil {
		return nil, fmt.Errorf("Attestation_1: %w", err)
	}

	// Field 1: Attestation_2
	if dst, err = c.Attestation_2.MarshalSSZTo(dst); err != nil {
		return nil, fmt.Errorf("Attestation_2: %w", err)
	}
	return dst, err
}

func (c *AttesterSlashingIzar) UnmarshalSSZ(buf []byte) error {
	var err error
	size := uint64(len(buf))
	if size < 8 {
		return ssz.ErrSize
	}

	sszVarOffset0 := ssz.ReadOffset(buf[0:4]) // c.Attestation_1
	if sszVarOffset0 != 8 {
		return ssz.ErrInvalidVariableOffset
	}
	if sszVarOffset0 > size {
		return ssz.ErrOffset
	}
	sszVarOffset1 := ssz.ReadOffset(buf[4:8]) // c.Attestation_2
	if sszVarOffset1 > size || sszVarOffset1 < sszVarOffset0 {
		return ssz.ErrOffset
	}
	sszSlice0 := buf[sszVarOffset0:sszVarOffset1] // c.Attestation_1
	sszSlice1 := buf[sszVarOffset1:]              // c.Attestation_2

	// Field 0: Attestation_1
	c.Attestation_1 = new(IndexedAttestationIzar)
	if err = c.Attestation_1.UnmarshalSSZ(sszSlice0); err != nil {
		return fmt.Errorf("Attestation_1: %w", err)
	}

	// Field 1: Attestation_2
	c.Attestation_2 = new(IndexedAttestationIzar)
	if err = c.Attestation_2.UnmarshalSSZ(sszSlice1); err != nil {
		return fmt.Errorf("Attestation_2: %w", err)
	}
	return err
}

func (c *AttesterSlashingIzar) HashTreeRoot() ([32]byte, error) {
	hh := ssz.DefaultHasherPool.Get()
	if err := c.HashTreeRootWith(hh); err != nil {
		ssz.DefaultHasherPool.Put(hh)
		return [32]byte{}, err
	}
	root, err := hh.HashRoot()
	ssz.DefaultHasherPool.Put(hh)
	return root, err
}

func (c *AttesterSlashingIzar) HashTreeRootWith(hh *ssz.Hasher) (err error) {
	indx := hh.Index()
	// Field 0: Attestation_1
	if err := c.Attestation_1.HashTreeRootWith(hh); err != nil {
		return fmt.Errorf("Attestation_1: %w", err)
	}
	// Field 1: Attestation_2
	if err := c.Attestation_2.HashTreeRootWith(hh); err != nil {
		return fmt.Errorf("Attestation_2: %w", err)
	}
	hh.Merkleize(indx)
	return nil
}

func (c *BeaconBlockBodyIzar) SizeSSZ() int {
	size := 1372
	size += len(c.ProposerSlashings) * 4752
	for _, o := range c.AttesterSlashings {
		size += 4
		size += o.SizeSSZ()
	}
	for _, o := range c.Attestations {
		size += 4
		size += o.SizeSSZ()
	}
	if c.SignedExecutionPayloadBid == nil {
		c.SignedExecutionPayloadBid = new(SignedExecutionPayloadBidIzar)
	}
	size += c.SignedExecutionPayloadBid.SizeSSZ()
	if c.ParentExecutionRequests == nil {
		c.ParentExecutionRequests = new(v1.ExecutionRequestsIzar)
	}
	size += c.ParentExecutionRequests.SizeSSZ()
	return size
}

func (c *BeaconBlockBodyIzar) MarshalSSZ() ([]byte, error) {
	buf := make([]byte, c.SizeSSZ())
	return c.MarshalSSZTo(buf[:0])
}

func (c *BeaconBlockBodyIzar) MarshalSSZTo(dst []byte) ([]byte, error) {
	var err error
	offset := 1372

	// Field 0: RandaoReveal
	if len(c.RandaoReveal) != 33 {
		return nil, ssz.ErrBytesLength
	}
	for _, o := range c.RandaoReveal {
		if len(o) != 40 {
			return nil, ssz.ErrBytesLength
		}
		dst = append(dst, o...)
	}

	// Field 1: Graffiti
	if len(c.Graffiti) != 32 {
		return nil, ssz.ErrBytesLength
	}
	dst = append(dst, c.Graffiti...)

	// Field 2: ProposerSlashings
	dst = ssz.WriteOffset(dst, offset)
	offset += len(c.ProposerSlashings) * 4752

	// Field 3: AttesterSlashings
	dst = ssz.WriteOffset(dst, offset)
	for _, o := range c.AttesterSlashings {
		offset += 4
		offset += o.SizeSSZ()
	}

	// Field 4: Attestations
	dst = ssz.WriteOffset(dst, offset)
	for _, o := range c.Attestations {
		offset += 4
		offset += o.SizeSSZ()
	}

	// Field 5: SignedExecutionPayloadBid
	if c.SignedExecutionPayloadBid == nil {
		c.SignedExecutionPayloadBid = new(SignedExecutionPayloadBidIzar)
	}
	dst = ssz.WriteOffset(dst, offset)
	offset += c.SignedExecutionPayloadBid.SizeSSZ()

	// Field 6: ParentExecutionRequests
	if c.ParentExecutionRequests == nil {
		c.ParentExecutionRequests = new(v1.ExecutionRequestsIzar)
	}
	dst = ssz.WriteOffset(dst, offset)
	offset += c.ParentExecutionRequests.SizeSSZ()

	// Field 2: ProposerSlashings
	for _, o := range c.ProposerSlashings {
		if dst, err = o.MarshalSSZTo(dst); err != nil {
			return nil, fmt.Errorf("ProposerSlashings: %w", err)
		}
	}

	// Field 3: AttesterSlashings
	{
		offset = 4 * len(c.AttesterSlashings)
		for _, o := range c.AttesterSlashings {
			dst = ssz.WriteOffset(dst, offset)
			offset += o.SizeSSZ()
		}
	}
	for _, o := range c.AttesterSlashings {
		if dst, err = o.MarshalSSZTo(dst); err != nil {
			return nil, fmt.Errorf("AttesterSlashings: %w", err)
		}
	}

	// Field 4: Attestations
	{
		offset = 4 * len(c.Attestations)
		for _, o := range c.Attestations {
			dst = ssz.WriteOffset(dst, offset)
			offset += o.SizeSSZ()
		}
	}
	for _, o := range c.Attestations {
		if dst, err = o.MarshalSSZTo(dst); err != nil {
			return nil, fmt.Errorf("Attestations: %w", err)
		}
	}

	// Field 5: SignedExecutionPayloadBid
	if dst, err = c.SignedExecutionPayloadBid.MarshalSSZTo(dst); err != nil {
		return nil, fmt.Errorf("SignedExecutionPayloadBid: %w", err)
	}

	// Field 6: ParentExecutionRequests
	if dst, err = c.ParentExecutionRequests.MarshalSSZTo(dst); err != nil {
		return nil, fmt.Errorf("ParentExecutionRequests: %w", err)
	}
	return dst, err
}

func (c *BeaconBlockBodyIzar) UnmarshalSSZ(buf []byte) error {
	var err error
	size := uint64(len(buf))
	if size < 1372 {
		return ssz.ErrSize
	}

	sszSlice0 := buf[0:1320]    // c.RandaoReveal
	sszSlice1 := buf[1320:1352] // c.Graffiti

	sszVarOffset2 := ssz.ReadOffset(buf[1352:1356]) // c.ProposerSlashings
	if sszVarOffset2 != 1372 {
		return ssz.ErrInvalidVariableOffset
	}
	if sszVarOffset2 > size {
		return ssz.ErrOffset
	}
	sszVarOffset3 := ssz.ReadOffset(buf[1356:1360]) // c.AttesterSlashings
	if sszVarOffset3 > size || sszVarOffset3 < sszVarOffset2 {
		return ssz.ErrOffset
	}
	sszVarOffset4 := ssz.ReadOffset(buf[1360:1364]) // c.Attestations
	if sszVarOffset4 > size || sszVarOffset4 < sszVarOffset3 {
		return ssz.ErrOffset
	}
	sszVarOffset5 := ssz.ReadOffset(buf[1364:1368]) // c.SignedExecutionPayloadBid
	if sszVarOffset5 > size || sszVarOffset5 < sszVarOffset4 {
		return ssz.ErrOffset
	}
	sszVarOffset6 := ssz.ReadOffset(buf[1368:1372]) // c.ParentExecutionRequests
	if sszVarOffset6 > size || sszVarOffset6 < sszVarOffset5 {
		return ssz.ErrOffset
	}
	sszSlice2 := buf[sszVarOffset2:sszVarOffset3] // c.ProposerSlashings
	sszSlice3 := buf[sszVarOffset3:sszVarOffset4] // c.AttesterSlashings
	sszSlice4 := buf[sszVarOffset4:sszVarOffset5] // c.Attestations
	sszSlice5 := buf[sszVarOffset5:sszVarOffset6] // c.SignedExecutionPayloadBid
	sszSlice6 := buf[sszVarOffset6:]              // c.ParentExecutionRequests

	// Field 0: RandaoReveal
	{
		c.RandaoReveal = make([][]byte, 33)
		for i := 0; i < 33; i++ {
			var tmp []byte

			tmpSlice := sszSlice0[i*40 : (1+i)*40]
			tmp = make([]byte, 0, 40)
			tmp = append(tmp, tmpSlice...)
			c.RandaoReveal[i] = tmp
		}
	}

	// Field 1: Graffiti
	c.Graffiti = make([]byte, 0, 32)
	c.Graffiti = append(c.Graffiti, sszSlice1...)

	// Field 2: ProposerSlashings
	{
		if len(sszSlice2)%4752 != 0 {
			return fmt.Errorf("misaligned bytes: c.ProposerSlashings length is %d, which is not a multiple of 4752: %w", len(sszSlice2), ssz.ErrIncorrectListSize)
		}
		numElem := len(sszSlice2) / 4752
		if numElem > 16 {
			return fmt.Errorf("ssz-max exceeded: c.ProposerSlashings has %d elements, ssz-max is 16: %w", numElem, ssz.ErrListTooBig)
		}
		c.ProposerSlashings = make([]*ProposerSlashingIzar, numElem)
		for i := 0; i < numElem; i++ {
			var tmp *ProposerSlashingIzar
			tmp = new(ProposerSlashingIzar)
			tmpSlice := sszSlice2[i*4752 : (1+i)*4752]
			if err = tmp.UnmarshalSSZ(tmpSlice); err != nil {
				return fmt.Errorf("ProposerSlashings: %w", err)
			}
			c.ProposerSlashings[i] = tmp
		}
	}

	// Field 3: AttesterSlashings
	{
		// empty lists are zero length, so make sure there is room for an offset
		// before attempting to unmarshal it
		if len(sszSlice3) > 3 {
			startOffset := ssz.ReadOffset(sszSlice3[0:4])
			if startOffset == 0 {
				return fmt.Errorf("encountered invalid offset of 0 when decoding c.AttesterSlashings")
			}
			if startOffset%4 != 0 {
				return fmt.Errorf("misaligned list bytes: when decoding c.AttesterSlashings, end-of-list offset is %d, which is not a multiple of 4 (offset size)", startOffset)
			}
			listLen := startOffset / 4
			if listLen > 1 {
				return fmt.Errorf("ssz-max exceeded: c.AttesterSlashings has %d elements, ssz-max is 1: %w", listLen, ssz.ErrListTooBig)
			}
			totalVarBytes := uint64(len(sszSlice3))
			if totalVarBytes < startOffset {
				return fmt.Errorf("list bytes too short to contain an offset when decoding c.AttesterSlashings")
			}
			c.AttesterSlashings = make([]*AttesterSlashingIzar, listLen)
			var tmpSlice []byte
			for i := uint64(0); i < listLen; i++ {
				var tmp *AttesterSlashingIzar
				tmp = new(AttesterSlashingIzar)
				endOffset := totalVarBytes
				if i+1 != listLen {
					endOffset = ssz.ReadOffset(sszSlice3[(i+1)*4 : (i+2)*4])
					if totalVarBytes < endOffset {
						return fmt.Errorf("offset %d points past the end of buffer when decoding c.AttesterSlashings", endOffset)
					}
				}
				if endOffset < startOffset {
					return fmt.Errorf("offset %d is not greater than start offset %d when decoding c.AttesterSlashings", endOffset, startOffset)
				}
				tmpSlice = sszSlice3[startOffset:endOffset]
				if err = tmp.UnmarshalSSZ(tmpSlice); err != nil {
					return fmt.Errorf("AttesterSlashings: %w", err)
				}
				c.AttesterSlashings[i] = tmp
				startOffset = endOffset
			}
		} else {
			if len(sszSlice3) > 0 {
				return fmt.Errorf("list bytes too short to contain an offset when decoding c.AttesterSlashings")
			}
			c.AttesterSlashings = make([]*AttesterSlashingIzar, 0)
		}
	}

	// Field 4: Attestations
	{
		// empty lists are zero length, so make sure there is room for an offset
		// before attempting to unmarshal it
		if len(sszSlice4) > 3 {
			startOffset := ssz.ReadOffset(sszSlice4[0:4])
			if startOffset == 0 {
				return fmt.Errorf("encountered invalid offset of 0 when decoding c.Attestations")
			}
			if startOffset%4 != 0 {
				return fmt.Errorf("misaligned list bytes: when decoding c.Attestations, end-of-list offset is %d, which is not a multiple of 4 (offset size)", startOffset)
			}
			listLen := startOffset / 4
			if listLen > 16 {
				return fmt.Errorf("ssz-max exceeded: c.Attestations has %d elements, ssz-max is 16: %w", listLen, ssz.ErrListTooBig)
			}
			totalVarBytes := uint64(len(sszSlice4))
			if totalVarBytes < startOffset {
				return fmt.Errorf("list bytes too short to contain an offset when decoding c.Attestations")
			}
			c.Attestations = make([]*AttestationIzar, listLen)
			var tmpSlice []byte
			for i := uint64(0); i < listLen; i++ {
				var tmp *AttestationIzar
				tmp = new(AttestationIzar)
				endOffset := totalVarBytes
				if i+1 != listLen {
					endOffset = ssz.ReadOffset(sszSlice4[(i+1)*4 : (i+2)*4])
					if totalVarBytes < endOffset {
						return fmt.Errorf("offset %d points past the end of buffer when decoding c.Attestations", endOffset)
					}
				}
				if endOffset < startOffset {
					return fmt.Errorf("offset %d is not greater than start offset %d when decoding c.Attestations", endOffset, startOffset)
				}
				tmpSlice = sszSlice4[startOffset:endOffset]
				if err = tmp.UnmarshalSSZ(tmpSlice); err != nil {
					return fmt.Errorf("Attestations: %w", err)
				}
				c.Attestations[i] = tmp
				startOffset = endOffset
			}
		} else {
			if len(sszSlice4) > 0 {
				return fmt.Errorf("list bytes too short to contain an offset when decoding c.Attestations")
			}
			c.Attestations = make([]*AttestationIzar, 0)
		}
	}

	// Field 5: SignedExecutionPayloadBid
	c.SignedExecutionPayloadBid = new(SignedExecutionPayloadBidIzar)
	if err = c.SignedExecutionPayloadBid.UnmarshalSSZ(sszSlice5); err != nil {
		return fmt.Errorf("SignedExecutionPayloadBid: %w", err)
	}

	// Field 6: ParentExecutionRequests
	c.ParentExecutionRequests = new(v1.ExecutionRequestsIzar)
	if err = c.ParentExecutionRequests.UnmarshalSSZ(sszSlice6); err != nil {
		return fmt.Errorf("ParentExecutionRequests: %w", err)
	}
	return err
}

func (c *BeaconBlockBodyIzar) HashTreeRoot() ([32]byte, error) {
	return c.ProgressiveHashTreeRoot()
}

func (c *BeaconBlockBodyIzar) HashTreeRootWith(hh *ssz.Hasher) error {
	return c.ProgressiveHashTreeRootWith(hh)
}

var activeFieldsBeaconBlockBodyIzar = []byte{0b00111101, 0b00010100}

func (c *BeaconBlockBodyIzar) ProgressiveHashTreeRoot() ([32]byte, error) {
	hh := ssz.DefaultHasherPool.Get()
	if err := c.ProgressiveHashTreeRootWith(hh); err != nil {
		ssz.DefaultHasherPool.Put(hh)
		return [32]byte{}, err
	}
	root, err := hh.HashRoot()
	ssz.DefaultHasherPool.Put(hh)
	return root, err
}

func (c *BeaconBlockBodyIzar) ProgressiveHashTreeRootWith(hh *ssz.Hasher) (err error) {
	indx := hh.Index()
	// Position 0: RandaoReveal
	{
		if len(c.RandaoReveal) != 33 {
			return ssz.ErrVectorLength
		}
		subIndx := hh.Index()
		for _, o := range c.RandaoReveal {
			if len(o) != 40 {
				return ssz.ErrBytesLength
			}
			hh.PutBytes(o)
		}
		hh.Merkleize(subIndx)
	}
	// Position 1: inactive (zero chunk)
	hh.PutBool(false)
	// Position 2: Graffiti
	if len(c.Graffiti) != 32 {
		return ssz.ErrBytesLength
	}
	hh.PutBytes(c.Graffiti)
	// Position 3: ProposerSlashings
	{
		subIndx := hh.Index()
		for _, o := range c.ProposerSlashings {
			if err := o.HashTreeRootWith(hh); err != nil {
				return fmt.Errorf("ProposerSlashings: %w", err)
			}
		}
		hh.MerkleizeProgressiveWithMixin(subIndx, uint64(len(c.ProposerSlashings)))
	}
	// Position 4: AttesterSlashings
	{
		subIndx := hh.Index()
		for _, o := range c.AttesterSlashings {
			if err := o.HashTreeRootWith(hh); err != nil {
				return fmt.Errorf("AttesterSlashings: %w", err)
			}
		}
		hh.MerkleizeProgressiveWithMixin(subIndx, uint64(len(c.AttesterSlashings)))
	}
	// Position 5: Attestations
	{
		subIndx := hh.Index()
		for _, o := range c.Attestations {
			if err := o.HashTreeRootWith(hh); err != nil {
				return fmt.Errorf("Attestations: %w", err)
			}
		}
		hh.MerkleizeProgressiveWithMixin(subIndx, uint64(len(c.Attestations)))
	}
	// Position 6: inactive (zero chunk)
	hh.PutBool(false)
	// Position 7: inactive (zero chunk)
	hh.PutBool(false)
	// Position 8: inactive (zero chunk)
	hh.PutBool(false)
	// Position 9: inactive (zero chunk)
	hh.PutBool(false)
	// Position 10: SignedExecutionPayloadBid
	if err := c.SignedExecutionPayloadBid.HashTreeRootWith(hh); err != nil {
		return fmt.Errorf("SignedExecutionPayloadBid: %w", err)
	}
	// Position 11: inactive (zero chunk)
	hh.PutBool(false)
	// Position 12: ParentExecutionRequests
	if err := c.ParentExecutionRequests.HashTreeRootWith(hh); err != nil {
		return fmt.Errorf("ParentExecutionRequests: %w", err)
	}
	hh.MerkleizeProgressiveWithActiveFields(indx, activeFieldsBeaconBlockBodyIzar)
	return nil
}

func (c *BeaconBlockIzar) SizeSSZ() int {
	size := 84
	if c.Body == nil {
		c.Body = new(BeaconBlockBodyIzar)
	}
	size += c.Body.SizeSSZ()
	return size
}

func (c *BeaconBlockIzar) MarshalSSZ() ([]byte, error) {
	buf := make([]byte, c.SizeSSZ())
	return c.MarshalSSZTo(buf[:0])
}

func (c *BeaconBlockIzar) MarshalSSZTo(dst []byte) ([]byte, error) {
	var err error
	offset := 84

	// Field 0: Slot
	if dst, err = c.Slot.MarshalSSZTo(dst); err != nil {
		return nil, fmt.Errorf("Slot: %w", err)
	}

	// Field 1: ProposerIndex
	if dst, err = c.ProposerIndex.MarshalSSZTo(dst); err != nil {
		return nil, fmt.Errorf("ProposerIndex: %w", err)
	}

	// Field 2: ParentRoot
	if len(c.ParentRoot) != 32 {
		return nil, ssz.ErrBytesLength
	}
	dst = append(dst, c.ParentRoot...)

	// Field 3: StateRoot
	if len(c.StateRoot) != 32 {
		return nil, ssz.ErrBytesLength
	}
	dst = append(dst, c.StateRoot...)

	// Field 4: Body
	if c.Body == nil {
		c.Body = new(BeaconBlockBodyIzar)
	}
	dst = ssz.WriteOffset(dst, offset)
	offset += c.Body.SizeSSZ()

	// Field 4: Body
	if dst, err = c.Body.MarshalSSZTo(dst); err != nil {
		return nil, fmt.Errorf("Body: %w", err)
	}
	return dst, err
}

func (c *BeaconBlockIzar) UnmarshalSSZ(buf []byte) error {
	var err error
	size := uint64(len(buf))
	if size < 84 {
		return ssz.ErrSize
	}

	sszSlice0 := buf[0:8]   // c.Slot
	sszSlice1 := buf[8:16]  // c.ProposerIndex
	sszSlice2 := buf[16:48] // c.ParentRoot
	sszSlice3 := buf[48:80] // c.StateRoot

	sszVarOffset4 := ssz.ReadOffset(buf[80:84]) // c.Body
	if sszVarOffset4 != 84 {
		return ssz.ErrInvalidVariableOffset
	}
	if sszVarOffset4 > size {
		return ssz.ErrOffset
	}
	sszSlice4 := buf[sszVarOffset4:] // c.Body

	// Field 0: Slot
	if err = c.Slot.UnmarshalSSZ(sszSlice0); err != nil {
		return fmt.Errorf("Slot: %w", err)
	}

	// Field 1: ProposerIndex
	if err = c.ProposerIndex.UnmarshalSSZ(sszSlice1); err != nil {
		return fmt.Errorf("ProposerIndex: %w", err)
	}

	// Field 2: ParentRoot
	c.ParentRoot = make([]byte, 0, 32)
	c.ParentRoot = append(c.ParentRoot, sszSlice2...)

	// Field 3: StateRoot
	c.StateRoot = make([]byte, 0, 32)
	c.StateRoot = append(c.StateRoot, sszSlice3...)

	// Field 4: Body
	c.Body = new(BeaconBlockBodyIzar)
	if err = c.Body.UnmarshalSSZ(sszSlice4); err != nil {
		return fmt.Errorf("Body: %w", err)
	}
	return err
}

func (c *BeaconBlockIzar) HashTreeRoot() ([32]byte, error) {
	hh := ssz.DefaultHasherPool.Get()
	if err := c.HashTreeRootWith(hh); err != nil {
		ssz.DefaultHasherPool.Put(hh)
		return [32]byte{}, err
	}
	root, err := hh.HashRoot()
	ssz.DefaultHasherPool.Put(hh)
	return root, err
}

func (c *BeaconBlockIzar) HashTreeRootWith(hh *ssz.Hasher) (err error) {
	indx := hh.Index()
	// Field 0: Slot
	if err := c.Slot.HashTreeRootWith(hh); err != nil {
		return fmt.Errorf("Slot: %w", err)
	}
	// Field 1: ProposerIndex
	if err := c.ProposerIndex.HashTreeRootWith(hh); err != nil {
		return fmt.Errorf("ProposerIndex: %w", err)
	}
	// Field 2: ParentRoot
	if len(c.ParentRoot) != 32 {
		return ssz.ErrBytesLength
	}
	hh.PutBytes(c.ParentRoot)
	// Field 3: StateRoot
	if len(c.StateRoot) != 32 {
		return ssz.ErrBytesLength
	}
	hh.PutBytes(c.StateRoot)
	// Field 4: Body
	if err := c.Body.HashTreeRootWith(hh); err != nil {
		return fmt.Errorf("Body: %w", err)
	}
	hh.Merkleize(indx)
	return nil
}

func (c *BlindedExecutionPayloadEnvelopeIzar) SizeSSZ() int {
	size := 148
	if c.ExecutionRequests == nil {
		c.ExecutionRequests = new(v1.ExecutionRequestsIzar)
	}
	size += c.ExecutionRequests.SizeSSZ()
	return size
}

func (c *BlindedExecutionPayloadEnvelopeIzar) MarshalSSZ() ([]byte, error) {
	buf := make([]byte, c.SizeSSZ())
	return c.MarshalSSZTo(buf[:0])
}

func (c *BlindedExecutionPayloadEnvelopeIzar) MarshalSSZTo(dst []byte) ([]byte, error) {
	var err error
	offset := 148

	// Field 0: BlockHash
	if len(c.BlockHash) != 32 {
		return nil, ssz.ErrBytesLength
	}
	dst = append(dst, c.BlockHash...)

	// Field 1: ExecutionRequests
	if c.ExecutionRequests == nil {
		c.ExecutionRequests = new(v1.ExecutionRequestsIzar)
	}
	dst = ssz.WriteOffset(dst, offset)
	offset += c.ExecutionRequests.SizeSSZ()

	// Field 2: BuilderIndex
	if dst, err = c.BuilderIndex.MarshalSSZTo(dst); err != nil {
		return nil, fmt.Errorf("BuilderIndex: %w", err)
	}

	// Field 3: BeaconBlockRoot
	if len(c.BeaconBlockRoot) != 32 {
		return nil, ssz.ErrBytesLength
	}
	dst = append(dst, c.BeaconBlockRoot...)

	// Field 4: Slot
	if dst, err = c.Slot.MarshalSSZTo(dst); err != nil {
		return nil, fmt.Errorf("Slot: %w", err)
	}

	// Field 5: ParentBlockHash
	if len(c.ParentBlockHash) != 32 {
		return nil, ssz.ErrBytesLength
	}
	dst = append(dst, c.ParentBlockHash...)

	// Field 6: ParentBeaconBlockRoot
	if len(c.ParentBeaconBlockRoot) != 32 {
		return nil, ssz.ErrBytesLength
	}
	dst = append(dst, c.ParentBeaconBlockRoot...)

	// Field 1: ExecutionRequests
	if dst, err = c.ExecutionRequests.MarshalSSZTo(dst); err != nil {
		return nil, fmt.Errorf("ExecutionRequests: %w", err)
	}
	return dst, err
}

func (c *BlindedExecutionPayloadEnvelopeIzar) UnmarshalSSZ(buf []byte) error {
	var err error
	size := uint64(len(buf))
	if size < 148 {
		return ssz.ErrSize
	}

	sszSlice0 := buf[0:32]    // c.BlockHash
	sszSlice2 := buf[36:44]   // c.BuilderIndex
	sszSlice3 := buf[44:76]   // c.BeaconBlockRoot
	sszSlice4 := buf[76:84]   // c.Slot
	sszSlice5 := buf[84:116]  // c.ParentBlockHash
	sszSlice6 := buf[116:148] // c.ParentBeaconBlockRoot

	sszVarOffset1 := ssz.ReadOffset(buf[32:36]) // c.ExecutionRequests
	if sszVarOffset1 != 148 {
		return ssz.ErrInvalidVariableOffset
	}
	if sszVarOffset1 > size {
		return ssz.ErrOffset
	}
	sszSlice1 := buf[sszVarOffset1:] // c.ExecutionRequests

	// Field 0: BlockHash
	c.BlockHash = make([]byte, 0, 32)
	c.BlockHash = append(c.BlockHash, sszSlice0...)

	// Field 1: ExecutionRequests
	c.ExecutionRequests = new(v1.ExecutionRequestsIzar)
	if err = c.ExecutionRequests.UnmarshalSSZ(sszSlice1); err != nil {
		return fmt.Errorf("ExecutionRequests: %w", err)
	}

	// Field 2: BuilderIndex
	if err = c.BuilderIndex.UnmarshalSSZ(sszSlice2); err != nil {
		return fmt.Errorf("BuilderIndex: %w", err)
	}

	// Field 3: BeaconBlockRoot
	c.BeaconBlockRoot = make([]byte, 0, 32)
	c.BeaconBlockRoot = append(c.BeaconBlockRoot, sszSlice3...)

	// Field 4: Slot
	if err = c.Slot.UnmarshalSSZ(sszSlice4); err != nil {
		return fmt.Errorf("Slot: %w", err)
	}

	// Field 5: ParentBlockHash
	c.ParentBlockHash = make([]byte, 0, 32)
	c.ParentBlockHash = append(c.ParentBlockHash, sszSlice5...)

	// Field 6: ParentBeaconBlockRoot
	c.ParentBeaconBlockRoot = make([]byte, 0, 32)
	c.ParentBeaconBlockRoot = append(c.ParentBeaconBlockRoot, sszSlice6...)
	return err
}

func (c *BlindedExecutionPayloadEnvelopeIzar) HashTreeRoot() ([32]byte, error) {
	hh := ssz.DefaultHasherPool.Get()
	if err := c.HashTreeRootWith(hh); err != nil {
		ssz.DefaultHasherPool.Put(hh)
		return [32]byte{}, err
	}
	root, err := hh.HashRoot()
	ssz.DefaultHasherPool.Put(hh)
	return root, err
}

func (c *BlindedExecutionPayloadEnvelopeIzar) HashTreeRootWith(hh *ssz.Hasher) (err error) {
	indx := hh.Index()
	// Field 0: BlockHash
	if len(c.BlockHash) != 32 {
		return ssz.ErrBytesLength
	}
	hh.PutBytes(c.BlockHash)
	// Field 1: ExecutionRequests
	if err := c.ExecutionRequests.HashTreeRootWith(hh); err != nil {
		return fmt.Errorf("ExecutionRequests: %w", err)
	}
	// Field 2: BuilderIndex
	if err := c.BuilderIndex.HashTreeRootWith(hh); err != nil {
		return fmt.Errorf("BuilderIndex: %w", err)
	}
	// Field 3: BeaconBlockRoot
	if len(c.BeaconBlockRoot) != 32 {
		return ssz.ErrBytesLength
	}
	hh.PutBytes(c.BeaconBlockRoot)
	// Field 4: Slot
	if err := c.Slot.HashTreeRootWith(hh); err != nil {
		return fmt.Errorf("Slot: %w", err)
	}
	// Field 5: ParentBlockHash
	if len(c.ParentBlockHash) != 32 {
		return ssz.ErrBytesLength
	}
	hh.PutBytes(c.ParentBlockHash)
	// Field 6: ParentBeaconBlockRoot
	if len(c.ParentBeaconBlockRoot) != 32 {
		return ssz.ErrBytesLength
	}
	hh.PutBytes(c.ParentBeaconBlockRoot)
	hh.Merkleize(indx)
	return nil
}

func (c *BuilderIzar) SizeSSZ() int {
	size := 85

	return size
}

func (c *BuilderIzar) MarshalSSZ() ([]byte, error) {
	buf := make([]byte, c.SizeSSZ())
	return c.MarshalSSZTo(buf[:0])
}

func (c *BuilderIzar) MarshalSSZTo(dst []byte) ([]byte, error) {
	var err error

	// Field 0: Pubkey
	if len(c.Pubkey) != 40 {
		return nil, ssz.ErrBytesLength
	}
	dst = append(dst, c.Pubkey...)

	// Field 1: Version
	if len(c.Version) != 1 {
		return nil, ssz.ErrBytesLength
	}
	dst = append(dst, c.Version...)

	// Field 2: ExecutionAddress
	if len(c.ExecutionAddress) != 20 {
		return nil, ssz.ErrBytesLength
	}
	dst = append(dst, c.ExecutionAddress...)

	// Field 3: Balance
	if dst, err = c.Balance.MarshalSSZTo(dst); err != nil {
		return nil, fmt.Errorf("Balance: %w", err)
	}

	// Field 4: DepositEpoch
	if dst, err = c.DepositEpoch.MarshalSSZTo(dst); err != nil {
		return nil, fmt.Errorf("DepositEpoch: %w", err)
	}

	// Field 5: WithdrawableEpoch
	if dst, err = c.WithdrawableEpoch.MarshalSSZTo(dst); err != nil {
		return nil, fmt.Errorf("WithdrawableEpoch: %w", err)
	}

	return dst, err
}

func (c *BuilderIzar) UnmarshalSSZ(buf []byte) error {
	var err error
	size := uint64(len(buf))
	if size != 85 {
		return ssz.ErrSize
	}

	sszSlice0 := buf[0:40]  // c.Pubkey
	sszSlice1 := buf[40:41] // c.Version
	sszSlice2 := buf[41:61] // c.ExecutionAddress
	sszSlice3 := buf[61:69] // c.Balance
	sszSlice4 := buf[69:77] // c.DepositEpoch
	sszSlice5 := buf[77:85] // c.WithdrawableEpoch

	// Field 0: Pubkey
	c.Pubkey = make([]byte, 0, 40)
	c.Pubkey = append(c.Pubkey, sszSlice0...)

	// Field 1: Version
	c.Version = make([]byte, 0, 1)
	c.Version = append(c.Version, sszSlice1...)

	// Field 2: ExecutionAddress
	c.ExecutionAddress = make([]byte, 0, 20)
	c.ExecutionAddress = append(c.ExecutionAddress, sszSlice2...)

	// Field 3: Balance
	if err = c.Balance.UnmarshalSSZ(sszSlice3); err != nil {
		return fmt.Errorf("Balance: %w", err)
	}

	// Field 4: DepositEpoch
	if err = c.DepositEpoch.UnmarshalSSZ(sszSlice4); err != nil {
		return fmt.Errorf("DepositEpoch: %w", err)
	}

	// Field 5: WithdrawableEpoch
	if err = c.WithdrawableEpoch.UnmarshalSSZ(sszSlice5); err != nil {
		return fmt.Errorf("WithdrawableEpoch: %w", err)
	}
	return err
}

func (c *BuilderIzar) HashTreeRoot() ([32]byte, error) {
	hh := ssz.DefaultHasherPool.Get()
	if err := c.HashTreeRootWith(hh); err != nil {
		ssz.DefaultHasherPool.Put(hh)
		return [32]byte{}, err
	}
	root, err := hh.HashRoot()
	ssz.DefaultHasherPool.Put(hh)
	return root, err
}

func (c *BuilderIzar) HashTreeRootWith(hh *ssz.Hasher) (err error) {
	indx := hh.Index()
	// Field 0: Pubkey
	if len(c.Pubkey) != 40 {
		return ssz.ErrBytesLength
	}
	hh.PutBytes(c.Pubkey)
	// Field 1: Version
	if len(c.Version) != 1 {
		return ssz.ErrBytesLength
	}
	hh.PutBytes(c.Version)
	// Field 2: ExecutionAddress
	if len(c.ExecutionAddress) != 20 {
		return ssz.ErrBytesLength
	}
	hh.PutBytes(c.ExecutionAddress)
	// Field 3: Balance
	if err := c.Balance.HashTreeRootWith(hh); err != nil {
		return fmt.Errorf("Balance: %w", err)
	}
	// Field 4: DepositEpoch
	if err := c.DepositEpoch.HashTreeRootWith(hh); err != nil {
		return fmt.Errorf("DepositEpoch: %w", err)
	}
	// Field 5: WithdrawableEpoch
	if err := c.WithdrawableEpoch.HashTreeRootWith(hh); err != nil {
		return fmt.Errorf("WithdrawableEpoch: %w", err)
	}
	hh.Merkleize(indx)
	return nil
}

func (c *ExecutionPayloadEnvelopeIzar) SizeSSZ() int {
	size := 80
	if c.Payload == nil {
		c.Payload = new(v1.ExecutionPayloadGloas)
	}
	size += c.Payload.SizeSSZ()
	if c.ExecutionRequests == nil {
		c.ExecutionRequests = new(v1.ExecutionRequestsIzar)
	}
	size += c.ExecutionRequests.SizeSSZ()
	return size
}

func (c *ExecutionPayloadEnvelopeIzar) MarshalSSZ() ([]byte, error) {
	buf := make([]byte, c.SizeSSZ())
	return c.MarshalSSZTo(buf[:0])
}

func (c *ExecutionPayloadEnvelopeIzar) MarshalSSZTo(dst []byte) ([]byte, error) {
	var err error
	offset := 80

	// Field 0: Payload
	if c.Payload == nil {
		c.Payload = new(v1.ExecutionPayloadGloas)
	}
	dst = ssz.WriteOffset(dst, offset)
	offset += c.Payload.SizeSSZ()

	// Field 1: ExecutionRequests
	if c.ExecutionRequests == nil {
		c.ExecutionRequests = new(v1.ExecutionRequestsIzar)
	}
	dst = ssz.WriteOffset(dst, offset)
	offset += c.ExecutionRequests.SizeSSZ()

	// Field 2: BuilderIndex
	if dst, err = c.BuilderIndex.MarshalSSZTo(dst); err != nil {
		return nil, fmt.Errorf("BuilderIndex: %w", err)
	}

	// Field 3: BeaconBlockRoot
	if len(c.BeaconBlockRoot) != 32 {
		return nil, ssz.ErrBytesLength
	}
	dst = append(dst, c.BeaconBlockRoot...)

	// Field 4: ParentBeaconBlockRoot
	if len(c.ParentBeaconBlockRoot) != 32 {
		return nil, ssz.ErrBytesLength
	}
	dst = append(dst, c.ParentBeaconBlockRoot...)

	// Field 0: Payload
	if dst, err = c.Payload.MarshalSSZTo(dst); err != nil {
		return nil, fmt.Errorf("Payload: %w", err)
	}

	// Field 1: ExecutionRequests
	if dst, err = c.ExecutionRequests.MarshalSSZTo(dst); err != nil {
		return nil, fmt.Errorf("ExecutionRequests: %w", err)
	}
	return dst, err
}

func (c *ExecutionPayloadEnvelopeIzar) UnmarshalSSZ(buf []byte) error {
	var err error
	size := uint64(len(buf))
	if size < 80 {
		return ssz.ErrSize
	}

	sszSlice2 := buf[8:16]  // c.BuilderIndex
	sszSlice3 := buf[16:48] // c.BeaconBlockRoot
	sszSlice4 := buf[48:80] // c.ParentBeaconBlockRoot

	sszVarOffset0 := ssz.ReadOffset(buf[0:4]) // c.Payload
	if sszVarOffset0 != 80 {
		return ssz.ErrInvalidVariableOffset
	}
	if sszVarOffset0 > size {
		return ssz.ErrOffset
	}
	sszVarOffset1 := ssz.ReadOffset(buf[4:8]) // c.ExecutionRequests
	if sszVarOffset1 > size || sszVarOffset1 < sszVarOffset0 {
		return ssz.ErrOffset
	}
	sszSlice0 := buf[sszVarOffset0:sszVarOffset1] // c.Payload
	sszSlice1 := buf[sszVarOffset1:]              // c.ExecutionRequests

	// Field 0: Payload
	c.Payload = new(v1.ExecutionPayloadGloas)
	if err = c.Payload.UnmarshalSSZ(sszSlice0); err != nil {
		return fmt.Errorf("Payload: %w", err)
	}

	// Field 1: ExecutionRequests
	c.ExecutionRequests = new(v1.ExecutionRequestsIzar)
	if err = c.ExecutionRequests.UnmarshalSSZ(sszSlice1); err != nil {
		return fmt.Errorf("ExecutionRequests: %w", err)
	}

	// Field 2: BuilderIndex
	if err = c.BuilderIndex.UnmarshalSSZ(sszSlice2); err != nil {
		return fmt.Errorf("BuilderIndex: %w", err)
	}

	// Field 3: BeaconBlockRoot
	c.BeaconBlockRoot = make([]byte, 0, 32)
	c.BeaconBlockRoot = append(c.BeaconBlockRoot, sszSlice3...)

	// Field 4: ParentBeaconBlockRoot
	c.ParentBeaconBlockRoot = make([]byte, 0, 32)
	c.ParentBeaconBlockRoot = append(c.ParentBeaconBlockRoot, sszSlice4...)
	return err
}

func (c *ExecutionPayloadEnvelopeIzar) HashTreeRoot() ([32]byte, error) {
	return c.ProgressiveHashTreeRoot()
}

func (c *ExecutionPayloadEnvelopeIzar) HashTreeRootWith(hh *ssz.Hasher) error {
	return c.ProgressiveHashTreeRootWith(hh)
}

var activeFieldsExecutionPayloadEnvelopeIzar = []byte{0b00011111}

func (c *ExecutionPayloadEnvelopeIzar) ProgressiveHashTreeRoot() ([32]byte, error) {
	hh := ssz.DefaultHasherPool.Get()
	if err := c.ProgressiveHashTreeRootWith(hh); err != nil {
		ssz.DefaultHasherPool.Put(hh)
		return [32]byte{}, err
	}
	root, err := hh.HashRoot()
	ssz.DefaultHasherPool.Put(hh)
	return root, err
}

func (c *ExecutionPayloadEnvelopeIzar) ProgressiveHashTreeRootWith(hh *ssz.Hasher) (err error) {
	indx := hh.Index()
	// Position 0: Payload
	if err := c.Payload.HashTreeRootWith(hh); err != nil {
		return fmt.Errorf("Payload: %w", err)
	}
	// Position 1: ExecutionRequests
	if err := c.ExecutionRequests.HashTreeRootWith(hh); err != nil {
		return fmt.Errorf("ExecutionRequests: %w", err)
	}
	// Position 2: BuilderIndex
	if err := c.BuilderIndex.HashTreeRootWith(hh); err != nil {
		return fmt.Errorf("BuilderIndex: %w", err)
	}
	// Position 3: BeaconBlockRoot
	if len(c.BeaconBlockRoot) != 32 {
		return ssz.ErrBytesLength
	}
	hh.PutBytes(c.BeaconBlockRoot)
	// Position 4: ParentBeaconBlockRoot
	if len(c.ParentBeaconBlockRoot) != 32 {
		return ssz.ErrBytesLength
	}
	hh.PutBytes(c.ParentBeaconBlockRoot)
	hh.MerkleizeProgressiveWithActiveFields(indx, activeFieldsExecutionPayloadEnvelopeIzar)
	return nil
}

func (c *IndexedAttestationIzar) SizeSSZ() int {
	size := 136
	size += len(c.AttestingIndices) * 8
	size += len(c.Signatures) * 2264
	return size
}

func (c *IndexedAttestationIzar) MarshalSSZ() ([]byte, error) {
	buf := make([]byte, c.SizeSSZ())
	return c.MarshalSSZTo(buf[:0])
}

func (c *IndexedAttestationIzar) MarshalSSZTo(dst []byte) ([]byte, error) {
	var err error
	offset := 136

	// Field 0: AttestingIndices
	dst = ssz.WriteOffset(dst, offset)
	offset += len(c.AttestingIndices) * 8

	// Field 1: Data
	if c.Data == nil {
		c.Data = new(AttestationData)
	}
	if dst, err = c.Data.MarshalSSZTo(dst); err != nil {
		return nil, fmt.Errorf("Data: %w", err)
	}

	// Field 2: Signatures
	dst = ssz.WriteOffset(dst, offset)
	offset += len(c.Signatures) * 2264

	// Field 0: AttestingIndices
	for _, o := range c.AttestingIndices {
		dst = binary.LittleEndian.AppendUint64(dst, o)
	}

	// Field 2: Signatures
	for _, o := range c.Signatures {
		if len(o) != 2264 {
			return nil, ssz.ErrBytesLength
		}
		dst = append(dst, o...)
	}
	return dst, err
}

func (c *IndexedAttestationIzar) UnmarshalSSZ(buf []byte) error {
	var err error
	size := uint64(len(buf))
	if size < 136 {
		return ssz.ErrSize
	}

	sszSlice1 := buf[4:132] // c.Data

	sszVarOffset0 := ssz.ReadOffset(buf[0:4]) // c.AttestingIndices
	if sszVarOffset0 != 136 {
		return ssz.ErrInvalidVariableOffset
	}
	if sszVarOffset0 > size {
		return ssz.ErrOffset
	}
	sszVarOffset2 := ssz.ReadOffset(buf[132:136]) // c.Signatures
	if sszVarOffset2 > size || sszVarOffset2 < sszVarOffset0 {
		return ssz.ErrOffset
	}
	sszSlice0 := buf[sszVarOffset0:sszVarOffset2] // c.AttestingIndices
	sszSlice2 := buf[sszVarOffset2:]              // c.Signatures

	// Field 0: AttestingIndices
	{
		if len(sszSlice0)%8 != 0 {
			return fmt.Errorf("misaligned bytes: c.AttestingIndices length is %d, which is not a multiple of 8: %w", len(sszSlice0), ssz.ErrIncorrectListSize)
		}
		numElem := len(sszSlice0) / 8
		if numElem > 131072 {
			return fmt.Errorf("ssz-max exceeded: c.AttestingIndices has %d elements, ssz-max is 131072: %w", numElem, ssz.ErrListTooBig)
		}
		c.AttestingIndices = make([]uint64, numElem)
		for i := 0; i < numElem; i++ {
			var tmp uint64

			tmpSlice := sszSlice0[i*8 : (1+i)*8]
			tmp = binary.LittleEndian.Uint64(tmpSlice)
			c.AttestingIndices[i] = tmp
		}
	}

	// Field 1: Data
	c.Data = new(AttestationData)
	if err = c.Data.UnmarshalSSZ(sszSlice1); err != nil {
		return fmt.Errorf("Data: %w", err)
	}

	// Field 2: Signatures
	{
		if len(sszSlice2)%2264 != 0 {
			return fmt.Errorf("misaligned bytes: c.Signatures length is %d, which is not a multiple of 2264: %w", len(sszSlice2), ssz.ErrIncorrectListSize)
		}
		numElem := len(sszSlice2) / 2264
		if numElem > 131072 {
			return fmt.Errorf("ssz-max exceeded: c.Signatures has %d elements, ssz-max is 131072: %w", numElem, ssz.ErrListTooBig)
		}
		c.Signatures = make([][]byte, numElem)
		for i := 0; i < numElem; i++ {
			var tmp []byte

			tmpSlice := sszSlice2[i*2264 : (1+i)*2264]
			tmp = make([]byte, 0, 2264)
			tmp = append(tmp, tmpSlice...)
			c.Signatures[i] = tmp
		}
	}
	return err
}

func (c *IndexedAttestationIzar) HashTreeRoot() ([32]byte, error) {
	return c.ProgressiveHashTreeRoot()
}

func (c *IndexedAttestationIzar) HashTreeRootWith(hh *ssz.Hasher) error {
	return c.ProgressiveHashTreeRootWith(hh)
}

var activeFieldsIndexedAttestationIzar = []byte{0b00000111}

func (c *IndexedAttestationIzar) ProgressiveHashTreeRoot() ([32]byte, error) {
	hh := ssz.DefaultHasherPool.Get()
	if err := c.ProgressiveHashTreeRootWith(hh); err != nil {
		ssz.DefaultHasherPool.Put(hh)
		return [32]byte{}, err
	}
	root, err := hh.HashRoot()
	ssz.DefaultHasherPool.Put(hh)
	return root, err
}

func (c *IndexedAttestationIzar) ProgressiveHashTreeRootWith(hh *ssz.Hasher) (err error) {
	indx := hh.Index()
	// Position 0: AttestingIndices
	{
		subIndx := hh.Index()
		for _, o := range c.AttestingIndices {
			hh.AppendUint64(o)
		}
		hh.FillUpTo32()
		hh.MerkleizeProgressiveWithMixin(subIndx, uint64(len(c.AttestingIndices)))
	}
	// Position 1: Data
	if err := c.Data.HashTreeRootWith(hh); err != nil {
		return fmt.Errorf("Data: %w", err)
	}
	// Position 2: Signatures
	{
		subIndx := hh.Index()
		for _, o := range c.Signatures {
			if len(o) != 2264 {
				return ssz.ErrBytesLength
			}
			hh.PutBytes(o)
		}
		hh.MerkleizeProgressiveWithMixin(subIndx, uint64(len(c.Signatures)))
	}
	hh.MerkleizeProgressiveWithActiveFields(indx, activeFieldsIndexedAttestationIzar)
	return nil
}

func (c *PayloadAttestationMessageIzar) SizeSSZ() int {
	size := 2314

	return size
}

func (c *PayloadAttestationMessageIzar) MarshalSSZ() ([]byte, error) {
	buf := make([]byte, c.SizeSSZ())
	return c.MarshalSSZTo(buf[:0])
}

func (c *PayloadAttestationMessageIzar) MarshalSSZTo(dst []byte) ([]byte, error) {
	var err error

	// Field 0: ValidatorIndex
	if dst, err = c.ValidatorIndex.MarshalSSZTo(dst); err != nil {
		return nil, fmt.Errorf("ValidatorIndex: %w", err)
	}

	// Field 1: Data
	if c.Data == nil {
		c.Data = new(PayloadAttestationData)
	}
	if dst, err = c.Data.MarshalSSZTo(dst); err != nil {
		return nil, fmt.Errorf("Data: %w", err)
	}

	// Field 2: Signature
	if len(c.Signature) != 2264 {
		return nil, ssz.ErrBytesLength
	}
	dst = append(dst, c.Signature...)

	return dst, err
}

func (c *PayloadAttestationMessageIzar) UnmarshalSSZ(buf []byte) error {
	var err error
	size := uint64(len(buf))
	if size != 2314 {
		return ssz.ErrSize
	}

	sszSlice0 := buf[0:8]     // c.ValidatorIndex
	sszSlice1 := buf[8:50]    // c.Data
	sszSlice2 := buf[50:2314] // c.Signature

	// Field 0: ValidatorIndex
	if err = c.ValidatorIndex.UnmarshalSSZ(sszSlice0); err != nil {
		return fmt.Errorf("ValidatorIndex: %w", err)
	}

	// Field 1: Data
	c.Data = new(PayloadAttestationData)
	if err = c.Data.UnmarshalSSZ(sszSlice1); err != nil {
		return fmt.Errorf("Data: %w", err)
	}

	// Field 2: Signature
	c.Signature = make([]byte, 0, 2264)
	c.Signature = append(c.Signature, sszSlice2...)
	return err
}

func (c *PayloadAttestationMessageIzar) HashTreeRoot() ([32]byte, error) {
	hh := ssz.DefaultHasherPool.Get()
	if err := c.HashTreeRootWith(hh); err != nil {
		ssz.DefaultHasherPool.Put(hh)
		return [32]byte{}, err
	}
	root, err := hh.HashRoot()
	ssz.DefaultHasherPool.Put(hh)
	return root, err
}

func (c *PayloadAttestationMessageIzar) HashTreeRootWith(hh *ssz.Hasher) (err error) {
	indx := hh.Index()
	// Field 0: ValidatorIndex
	if err := c.ValidatorIndex.HashTreeRootWith(hh); err != nil {
		return fmt.Errorf("ValidatorIndex: %w", err)
	}
	// Field 1: Data
	if err := c.Data.HashTreeRootWith(hh); err != nil {
		return fmt.Errorf("Data: %w", err)
	}
	// Field 2: Signature
	if len(c.Signature) != 2264 {
		return ssz.ErrBytesLength
	}
	hh.PutBytes(c.Signature)
	hh.Merkleize(indx)
	return nil
}

func (c *PendingValidatorDeposit) SizeSSZ() int {
	size := 124

	return size
}

func (c *PendingValidatorDeposit) MarshalSSZ() ([]byte, error) {
	buf := make([]byte, c.SizeSSZ())
	return c.MarshalSSZTo(buf[:0])
}

func (c *PendingValidatorDeposit) MarshalSSZTo(dst []byte) ([]byte, error) {
	var err error

	// Field 0: Pubkey
	if len(c.Pubkey) != 40 {
		return nil, ssz.ErrBytesLength
	}
	dst = append(dst, c.Pubkey...)

	// Field 1: VrfRoot
	if len(c.VrfRoot) != 40 {
		return nil, ssz.ErrBytesLength
	}
	dst = append(dst, c.VrfRoot...)

	// Field 2: ExecutionAddress
	if len(c.ExecutionAddress) != 20 {
		return nil, ssz.ErrBytesLength
	}
	dst = append(dst, c.ExecutionAddress...)

	// Field 3: MaxEffectiveBalance
	dst = binary.LittleEndian.AppendUint64(dst, c.MaxEffectiveBalance)

	// Field 4: Amount
	dst = binary.LittleEndian.AppendUint64(dst, c.Amount)

	// Field 5: Slot
	if dst, err = c.Slot.MarshalSSZTo(dst); err != nil {
		return nil, fmt.Errorf("Slot: %w", err)
	}

	return dst, err
}

func (c *PendingValidatorDeposit) UnmarshalSSZ(buf []byte) error {
	var err error
	size := uint64(len(buf))
	if size != 124 {
		return ssz.ErrSize
	}

	sszSlice0 := buf[0:40]    // c.Pubkey
	sszSlice1 := buf[40:80]   // c.VrfRoot
	sszSlice2 := buf[80:100]  // c.ExecutionAddress
	sszSlice3 := buf[100:108] // c.MaxEffectiveBalance
	sszSlice4 := buf[108:116] // c.Amount
	sszSlice5 := buf[116:124] // c.Slot

	// Field 0: Pubkey
	c.Pubkey = make([]byte, 0, 40)
	c.Pubkey = append(c.Pubkey, sszSlice0...)

	// Field 1: VrfRoot
	c.VrfRoot = make([]byte, 0, 40)
	c.VrfRoot = append(c.VrfRoot, sszSlice1...)

	// Field 2: ExecutionAddress
	c.ExecutionAddress = make([]byte, 0, 20)
	c.ExecutionAddress = append(c.ExecutionAddress, sszSlice2...)

	// Field 3: MaxEffectiveBalance
	c.MaxEffectiveBalance = binary.LittleEndian.Uint64(sszSlice3)

	// Field 4: Amount
	c.Amount = binary.LittleEndian.Uint64(sszSlice4)

	// Field 5: Slot
	if err = c.Slot.UnmarshalSSZ(sszSlice5); err != nil {
		return fmt.Errorf("Slot: %w", err)
	}
	return err
}

func (c *PendingValidatorDeposit) HashTreeRoot() ([32]byte, error) {
	hh := ssz.DefaultHasherPool.Get()
	if err := c.HashTreeRootWith(hh); err != nil {
		ssz.DefaultHasherPool.Put(hh)
		return [32]byte{}, err
	}
	root, err := hh.HashRoot()
	ssz.DefaultHasherPool.Put(hh)
	return root, err
}

func (c *PendingValidatorDeposit) HashTreeRootWith(hh *ssz.Hasher) (err error) {
	indx := hh.Index()
	// Field 0: Pubkey
	if len(c.Pubkey) != 40 {
		return ssz.ErrBytesLength
	}
	hh.PutBytes(c.Pubkey)
	// Field 1: VrfRoot
	if len(c.VrfRoot) != 40 {
		return ssz.ErrBytesLength
	}
	hh.PutBytes(c.VrfRoot)
	// Field 2: ExecutionAddress
	if len(c.ExecutionAddress) != 20 {
		return ssz.ErrBytesLength
	}
	hh.PutBytes(c.ExecutionAddress)
	// Field 3: MaxEffectiveBalance
	hh.PutUint64(c.MaxEffectiveBalance)
	// Field 4: Amount
	hh.PutUint64(c.Amount)
	// Field 5: Slot
	if err := c.Slot.HashTreeRootWith(hh); err != nil {
		return fmt.Errorf("Slot: %w", err)
	}
	hh.Merkleize(indx)
	return nil
}

func (c *ProposerSlashingIzar) SizeSSZ() int {
	size := 4752

	return size
}

func (c *ProposerSlashingIzar) MarshalSSZ() ([]byte, error) {
	buf := make([]byte, c.SizeSSZ())
	return c.MarshalSSZTo(buf[:0])
}

func (c *ProposerSlashingIzar) MarshalSSZTo(dst []byte) ([]byte, error) {
	var err error

	// Field 0: Header_1
	if c.Header_1 == nil {
		c.Header_1 = new(SignedBeaconBlockHeaderIzar)
	}
	if dst, err = c.Header_1.MarshalSSZTo(dst); err != nil {
		return nil, fmt.Errorf("Header_1: %w", err)
	}

	// Field 1: Header_2
	if c.Header_2 == nil {
		c.Header_2 = new(SignedBeaconBlockHeaderIzar)
	}
	if dst, err = c.Header_2.MarshalSSZTo(dst); err != nil {
		return nil, fmt.Errorf("Header_2: %w", err)
	}

	return dst, err
}

func (c *ProposerSlashingIzar) UnmarshalSSZ(buf []byte) error {
	var err error
	size := uint64(len(buf))
	if size != 4752 {
		return ssz.ErrSize
	}

	sszSlice0 := buf[0:2376]    // c.Header_1
	sszSlice1 := buf[2376:4752] // c.Header_2

	// Field 0: Header_1
	c.Header_1 = new(SignedBeaconBlockHeaderIzar)
	if err = c.Header_1.UnmarshalSSZ(sszSlice0); err != nil {
		return fmt.Errorf("Header_1: %w", err)
	}

	// Field 1: Header_2
	c.Header_2 = new(SignedBeaconBlockHeaderIzar)
	if err = c.Header_2.UnmarshalSSZ(sszSlice1); err != nil {
		return fmt.Errorf("Header_2: %w", err)
	}
	return err
}

func (c *ProposerSlashingIzar) HashTreeRoot() ([32]byte, error) {
	hh := ssz.DefaultHasherPool.Get()
	if err := c.HashTreeRootWith(hh); err != nil {
		ssz.DefaultHasherPool.Put(hh)
		return [32]byte{}, err
	}
	root, err := hh.HashRoot()
	ssz.DefaultHasherPool.Put(hh)
	return root, err
}

func (c *ProposerSlashingIzar) HashTreeRootWith(hh *ssz.Hasher) (err error) {
	indx := hh.Index()
	// Field 0: Header_1
	if err := c.Header_1.HashTreeRootWith(hh); err != nil {
		return fmt.Errorf("Header_1: %w", err)
	}
	// Field 1: Header_2
	if err := c.Header_2.HashTreeRootWith(hh); err != nil {
		return fmt.Errorf("Header_2: %w", err)
	}
	hh.Merkleize(indx)
	return nil
}

func (c *SignedBeaconBlockHeaderIzar) SizeSSZ() int {
	size := 2376

	return size
}

func (c *SignedBeaconBlockHeaderIzar) MarshalSSZ() ([]byte, error) {
	buf := make([]byte, c.SizeSSZ())
	return c.MarshalSSZTo(buf[:0])
}

func (c *SignedBeaconBlockHeaderIzar) MarshalSSZTo(dst []byte) ([]byte, error) {
	var err error

	// Field 0: Header
	if c.Header == nil {
		c.Header = new(BeaconBlockHeader)
	}
	if dst, err = c.Header.MarshalSSZTo(dst); err != nil {
		return nil, fmt.Errorf("Header: %w", err)
	}

	// Field 1: Signature
	if len(c.Signature) != 2264 {
		return nil, ssz.ErrBytesLength
	}
	dst = append(dst, c.Signature...)

	return dst, err
}

func (c *SignedBeaconBlockHeaderIzar) UnmarshalSSZ(buf []byte) error {
	var err error
	size := uint64(len(buf))
	if size != 2376 {
		return ssz.ErrSize
	}

	sszSlice0 := buf[0:112]    // c.Header
	sszSlice1 := buf[112:2376] // c.Signature

	// Field 0: Header
	c.Header = new(BeaconBlockHeader)
	if err = c.Header.UnmarshalSSZ(sszSlice0); err != nil {
		return fmt.Errorf("Header: %w", err)
	}

	// Field 1: Signature
	c.Signature = make([]byte, 0, 2264)
	c.Signature = append(c.Signature, sszSlice1...)
	return err
}

func (c *SignedBeaconBlockHeaderIzar) HashTreeRoot() ([32]byte, error) {
	hh := ssz.DefaultHasherPool.Get()
	if err := c.HashTreeRootWith(hh); err != nil {
		ssz.DefaultHasherPool.Put(hh)
		return [32]byte{}, err
	}
	root, err := hh.HashRoot()
	ssz.DefaultHasherPool.Put(hh)
	return root, err
}

func (c *SignedBeaconBlockHeaderIzar) HashTreeRootWith(hh *ssz.Hasher) (err error) {
	indx := hh.Index()
	// Field 0: Header
	if err := c.Header.HashTreeRootWith(hh); err != nil {
		return fmt.Errorf("Header: %w", err)
	}
	// Field 1: Signature
	if len(c.Signature) != 2264 {
		return ssz.ErrBytesLength
	}
	hh.PutBytes(c.Signature)
	hh.Merkleize(indx)
	return nil
}

func (c *SignedBeaconBlockIzar) SizeSSZ() int {
	size := 2268
	if c.Block == nil {
		c.Block = new(BeaconBlockIzar)
	}
	size += c.Block.SizeSSZ()
	return size
}

func (c *SignedBeaconBlockIzar) MarshalSSZ() ([]byte, error) {
	buf := make([]byte, c.SizeSSZ())
	return c.MarshalSSZTo(buf[:0])
}

func (c *SignedBeaconBlockIzar) MarshalSSZTo(dst []byte) ([]byte, error) {
	var err error
	offset := 2268

	// Field 0: Block
	if c.Block == nil {
		c.Block = new(BeaconBlockIzar)
	}
	dst = ssz.WriteOffset(dst, offset)
	offset += c.Block.SizeSSZ()

	// Field 1: Signature
	if len(c.Signature) != 2264 {
		return nil, ssz.ErrBytesLength
	}
	dst = append(dst, c.Signature...)

	// Field 0: Block
	if dst, err = c.Block.MarshalSSZTo(dst); err != nil {
		return nil, fmt.Errorf("Block: %w", err)
	}
	return dst, err
}

func (c *SignedBeaconBlockIzar) UnmarshalSSZ(buf []byte) error {
	var err error
	size := uint64(len(buf))
	if size < 2268 {
		return ssz.ErrSize
	}

	sszSlice1 := buf[4:2268] // c.Signature

	sszVarOffset0 := ssz.ReadOffset(buf[0:4]) // c.Block
	if sszVarOffset0 != 2268 {
		return ssz.ErrInvalidVariableOffset
	}
	if sszVarOffset0 > size {
		return ssz.ErrOffset
	}
	sszSlice0 := buf[sszVarOffset0:] // c.Block

	// Field 0: Block
	c.Block = new(BeaconBlockIzar)
	if err = c.Block.UnmarshalSSZ(sszSlice0); err != nil {
		return fmt.Errorf("Block: %w", err)
	}

	// Field 1: Signature
	c.Signature = make([]byte, 0, 2264)
	c.Signature = append(c.Signature, sszSlice1...)
	return err
}

func (c *SignedBeaconBlockIzar) HashTreeRoot() ([32]byte, error) {
	hh := ssz.DefaultHasherPool.Get()
	if err := c.HashTreeRootWith(hh); err != nil {
		ssz.DefaultHasherPool.Put(hh)
		return [32]byte{}, err
	}
	root, err := hh.HashRoot()
	ssz.DefaultHasherPool.Put(hh)
	return root, err
}

func (c *SignedBeaconBlockIzar) HashTreeRootWith(hh *ssz.Hasher) (err error) {
	indx := hh.Index()
	// Field 0: Block
	if err := c.Block.HashTreeRootWith(hh); err != nil {
		return fmt.Errorf("Block: %w", err)
	}
	// Field 1: Signature
	if len(c.Signature) != 2264 {
		return ssz.ErrBytesLength
	}
	hh.PutBytes(c.Signature)
	hh.Merkleize(indx)
	return nil
}

func (c *SignedBlindedExecutionPayloadEnvelopeIzar) SizeSSZ() int {
	size := 2268
	if c.Message == nil {
		c.Message = new(BlindedExecutionPayloadEnvelopeIzar)
	}
	size += c.Message.SizeSSZ()
	return size
}

func (c *SignedBlindedExecutionPayloadEnvelopeIzar) MarshalSSZ() ([]byte, error) {
	buf := make([]byte, c.SizeSSZ())
	return c.MarshalSSZTo(buf[:0])
}

func (c *SignedBlindedExecutionPayloadEnvelopeIzar) MarshalSSZTo(dst []byte) ([]byte, error) {
	var err error
	offset := 2268

	// Field 0: Message
	if c.Message == nil {
		c.Message = new(BlindedExecutionPayloadEnvelopeIzar)
	}
	dst = ssz.WriteOffset(dst, offset)
	offset += c.Message.SizeSSZ()

	// Field 1: Signature
	if len(c.Signature) != 2264 {
		return nil, ssz.ErrBytesLength
	}
	dst = append(dst, c.Signature...)

	// Field 0: Message
	if dst, err = c.Message.MarshalSSZTo(dst); err != nil {
		return nil, fmt.Errorf("Message: %w", err)
	}
	return dst, err
}

func (c *SignedBlindedExecutionPayloadEnvelopeIzar) UnmarshalSSZ(buf []byte) error {
	var err error
	size := uint64(len(buf))
	if size < 2268 {
		return ssz.ErrSize
	}

	sszSlice1 := buf[4:2268] // c.Signature

	sszVarOffset0 := ssz.ReadOffset(buf[0:4]) // c.Message
	if sszVarOffset0 != 2268 {
		return ssz.ErrInvalidVariableOffset
	}
	if sszVarOffset0 > size {
		return ssz.ErrOffset
	}
	sszSlice0 := buf[sszVarOffset0:] // c.Message

	// Field 0: Message
	c.Message = new(BlindedExecutionPayloadEnvelopeIzar)
	if err = c.Message.UnmarshalSSZ(sszSlice0); err != nil {
		return fmt.Errorf("Message: %w", err)
	}

	// Field 1: Signature
	c.Signature = make([]byte, 0, 2264)
	c.Signature = append(c.Signature, sszSlice1...)
	return err
}

func (c *SignedBlindedExecutionPayloadEnvelopeIzar) HashTreeRoot() ([32]byte, error) {
	hh := ssz.DefaultHasherPool.Get()
	if err := c.HashTreeRootWith(hh); err != nil {
		ssz.DefaultHasherPool.Put(hh)
		return [32]byte{}, err
	}
	root, err := hh.HashRoot()
	ssz.DefaultHasherPool.Put(hh)
	return root, err
}

func (c *SignedBlindedExecutionPayloadEnvelopeIzar) HashTreeRootWith(hh *ssz.Hasher) (err error) {
	indx := hh.Index()
	// Field 0: Message
	if err := c.Message.HashTreeRootWith(hh); err != nil {
		return fmt.Errorf("Message: %w", err)
	}
	// Field 1: Signature
	if len(c.Signature) != 2264 {
		return ssz.ErrBytesLength
	}
	hh.PutBytes(c.Signature)
	hh.Merkleize(indx)
	return nil
}

func (c *SignedExecutionPayloadBidIzar) SizeSSZ() int {
	size := 2268
	if c.Message == nil {
		c.Message = new(ExecutionPayloadBid)
	}
	size += c.Message.SizeSSZ()
	return size
}

func (c *SignedExecutionPayloadBidIzar) MarshalSSZ() ([]byte, error) {
	buf := make([]byte, c.SizeSSZ())
	return c.MarshalSSZTo(buf[:0])
}

func (c *SignedExecutionPayloadBidIzar) MarshalSSZTo(dst []byte) ([]byte, error) {
	var err error
	offset := 2268

	// Field 0: Message
	if c.Message == nil {
		c.Message = new(ExecutionPayloadBid)
	}
	dst = ssz.WriteOffset(dst, offset)
	offset += c.Message.SizeSSZ()

	// Field 1: Signature
	if len(c.Signature) != 2264 {
		return nil, ssz.ErrBytesLength
	}
	dst = append(dst, c.Signature...)

	// Field 0: Message
	if dst, err = c.Message.MarshalSSZTo(dst); err != nil {
		return nil, fmt.Errorf("Message: %w", err)
	}
	return dst, err
}

func (c *SignedExecutionPayloadBidIzar) UnmarshalSSZ(buf []byte) error {
	var err error
	size := uint64(len(buf))
	if size < 2268 {
		return ssz.ErrSize
	}

	sszSlice1 := buf[4:2268] // c.Signature

	sszVarOffset0 := ssz.ReadOffset(buf[0:4]) // c.Message
	if sszVarOffset0 != 2268 {
		return ssz.ErrInvalidVariableOffset
	}
	if sszVarOffset0 > size {
		return ssz.ErrOffset
	}
	sszSlice0 := buf[sszVarOffset0:] // c.Message

	// Field 0: Message
	c.Message = new(ExecutionPayloadBid)
	if err = c.Message.UnmarshalSSZ(sszSlice0); err != nil {
		return fmt.Errorf("Message: %w", err)
	}

	// Field 1: Signature
	c.Signature = make([]byte, 0, 2264)
	c.Signature = append(c.Signature, sszSlice1...)
	return err
}

func (c *SignedExecutionPayloadBidIzar) HashTreeRoot() ([32]byte, error) {
	hh := ssz.DefaultHasherPool.Get()
	if err := c.HashTreeRootWith(hh); err != nil {
		ssz.DefaultHasherPool.Put(hh)
		return [32]byte{}, err
	}
	root, err := hh.HashRoot()
	ssz.DefaultHasherPool.Put(hh)
	return root, err
}

func (c *SignedExecutionPayloadBidIzar) HashTreeRootWith(hh *ssz.Hasher) (err error) {
	indx := hh.Index()
	// Field 0: Message
	if err := c.Message.HashTreeRootWith(hh); err != nil {
		return fmt.Errorf("Message: %w", err)
	}
	// Field 1: Signature
	if len(c.Signature) != 2264 {
		return ssz.ErrBytesLength
	}
	hh.PutBytes(c.Signature)
	hh.Merkleize(indx)
	return nil
}

func (c *SignedExecutionPayloadEnvelopeIzar) SizeSSZ() int {
	size := 2268
	if c.Message == nil {
		c.Message = new(ExecutionPayloadEnvelopeIzar)
	}
	size += c.Message.SizeSSZ()
	return size
}

func (c *SignedExecutionPayloadEnvelopeIzar) MarshalSSZ() ([]byte, error) {
	buf := make([]byte, c.SizeSSZ())
	return c.MarshalSSZTo(buf[:0])
}

func (c *SignedExecutionPayloadEnvelopeIzar) MarshalSSZTo(dst []byte) ([]byte, error) {
	var err error
	offset := 2268

	// Field 0: Message
	if c.Message == nil {
		c.Message = new(ExecutionPayloadEnvelopeIzar)
	}
	dst = ssz.WriteOffset(dst, offset)
	offset += c.Message.SizeSSZ()

	// Field 1: Signature
	if len(c.Signature) != 2264 {
		return nil, ssz.ErrBytesLength
	}
	dst = append(dst, c.Signature...)

	// Field 0: Message
	if dst, err = c.Message.MarshalSSZTo(dst); err != nil {
		return nil, fmt.Errorf("Message: %w", err)
	}
	return dst, err
}

func (c *SignedExecutionPayloadEnvelopeIzar) UnmarshalSSZ(buf []byte) error {
	var err error
	size := uint64(len(buf))
	if size < 2268 {
		return ssz.ErrSize
	}

	sszSlice1 := buf[4:2268] // c.Signature

	sszVarOffset0 := ssz.ReadOffset(buf[0:4]) // c.Message
	if sszVarOffset0 != 2268 {
		return ssz.ErrInvalidVariableOffset
	}
	if sszVarOffset0 > size {
		return ssz.ErrOffset
	}
	sszSlice0 := buf[sszVarOffset0:] // c.Message

	// Field 0: Message
	c.Message = new(ExecutionPayloadEnvelopeIzar)
	if err = c.Message.UnmarshalSSZ(sszSlice0); err != nil {
		return fmt.Errorf("Message: %w", err)
	}

	// Field 1: Signature
	c.Signature = make([]byte, 0, 2264)
	c.Signature = append(c.Signature, sszSlice1...)
	return err
}

func (c *SignedExecutionPayloadEnvelopeIzar) HashTreeRoot() ([32]byte, error) {
	hh := ssz.DefaultHasherPool.Get()
	if err := c.HashTreeRootWith(hh); err != nil {
		ssz.DefaultHasherPool.Put(hh)
		return [32]byte{}, err
	}
	root, err := hh.HashRoot()
	ssz.DefaultHasherPool.Put(hh)
	return root, err
}

func (c *SignedExecutionPayloadEnvelopeIzar) HashTreeRootWith(hh *ssz.Hasher) (err error) {
	indx := hh.Index()
	// Field 0: Message
	if err := c.Message.HashTreeRootWith(hh); err != nil {
		return fmt.Errorf("Message: %w", err)
	}
	// Field 1: Signature
	if len(c.Signature) != 2264 {
		return ssz.ErrBytesLength
	}
	hh.PutBytes(c.Signature)
	hh.Merkleize(indx)
	return nil
}

func (c *SignedProposerPreferencesIzar) SizeSSZ() int {
	size := 2340

	return size
}

func (c *SignedProposerPreferencesIzar) MarshalSSZ() ([]byte, error) {
	buf := make([]byte, c.SizeSSZ())
	return c.MarshalSSZTo(buf[:0])
}

func (c *SignedProposerPreferencesIzar) MarshalSSZTo(dst []byte) ([]byte, error) {
	var err error

	// Field 0: Message
	if c.Message == nil {
		c.Message = new(ProposerPreferences)
	}
	if dst, err = c.Message.MarshalSSZTo(dst); err != nil {
		return nil, fmt.Errorf("Message: %w", err)
	}

	// Field 1: Signature
	if len(c.Signature) != 2264 {
		return nil, ssz.ErrBytesLength
	}
	dst = append(dst, c.Signature...)

	return dst, err
}

func (c *SignedProposerPreferencesIzar) UnmarshalSSZ(buf []byte) error {
	var err error
	size := uint64(len(buf))
	if size != 2340 {
		return ssz.ErrSize
	}

	sszSlice0 := buf[0:76]    // c.Message
	sszSlice1 := buf[76:2340] // c.Signature

	// Field 0: Message
	c.Message = new(ProposerPreferences)
	if err = c.Message.UnmarshalSSZ(sszSlice0); err != nil {
		return fmt.Errorf("Message: %w", err)
	}

	// Field 1: Signature
	c.Signature = make([]byte, 0, 2264)
	c.Signature = append(c.Signature, sszSlice1...)
	return err
}

func (c *SignedProposerPreferencesIzar) HashTreeRoot() ([32]byte, error) {
	hh := ssz.DefaultHasherPool.Get()
	if err := c.HashTreeRootWith(hh); err != nil {
		ssz.DefaultHasherPool.Put(hh)
		return [32]byte{}, err
	}
	root, err := hh.HashRoot()
	ssz.DefaultHasherPool.Put(hh)
	return root, err
}

func (c *SignedProposerPreferencesIzar) HashTreeRootWith(hh *ssz.Hasher) (err error) {
	indx := hh.Index()
	// Field 0: Message
	if err := c.Message.HashTreeRootWith(hh); err != nil {
		return fmt.Errorf("Message: %w", err)
	}
	// Field 1: Signature
	if len(c.Signature) != 2264 {
		return ssz.ErrBytesLength
	}
	hh.PutBytes(c.Signature)
	hh.Merkleize(indx)
	return nil
}

func (c *SingleAttestationIzar) SizeSSZ() int {
	size := 2408

	return size
}

func (c *SingleAttestationIzar) MarshalSSZ() ([]byte, error) {
	buf := make([]byte, c.SizeSSZ())
	return c.MarshalSSZTo(buf[:0])
}

func (c *SingleAttestationIzar) MarshalSSZTo(dst []byte) ([]byte, error) {
	var err error

	// Field 0: CommitteeId
	if dst, err = c.CommitteeId.MarshalSSZTo(dst); err != nil {
		return nil, fmt.Errorf("CommitteeId: %w", err)
	}

	// Field 1: AttesterIndex
	if dst, err = c.AttesterIndex.MarshalSSZTo(dst); err != nil {
		return nil, fmt.Errorf("AttesterIndex: %w", err)
	}

	// Field 2: Data
	if c.Data == nil {
		c.Data = new(AttestationData)
	}
	if dst, err = c.Data.MarshalSSZTo(dst); err != nil {
		return nil, fmt.Errorf("Data: %w", err)
	}

	// Field 3: Signature
	if len(c.Signature) != 2264 {
		return nil, ssz.ErrBytesLength
	}
	dst = append(dst, c.Signature...)

	return dst, err
}

func (c *SingleAttestationIzar) UnmarshalSSZ(buf []byte) error {
	var err error
	size := uint64(len(buf))
	if size != 2408 {
		return ssz.ErrSize
	}

	sszSlice0 := buf[0:8]      // c.CommitteeId
	sszSlice1 := buf[8:16]     // c.AttesterIndex
	sszSlice2 := buf[16:144]   // c.Data
	sszSlice3 := buf[144:2408] // c.Signature

	// Field 0: CommitteeId
	if err = c.CommitteeId.UnmarshalSSZ(sszSlice0); err != nil {
		return fmt.Errorf("CommitteeId: %w", err)
	}

	// Field 1: AttesterIndex
	if err = c.AttesterIndex.UnmarshalSSZ(sszSlice1); err != nil {
		return fmt.Errorf("AttesterIndex: %w", err)
	}

	// Field 2: Data
	c.Data = new(AttestationData)
	if err = c.Data.UnmarshalSSZ(sszSlice2); err != nil {
		return fmt.Errorf("Data: %w", err)
	}

	// Field 3: Signature
	c.Signature = make([]byte, 0, 2264)
	c.Signature = append(c.Signature, sszSlice3...)
	return err
}

func (c *SingleAttestationIzar) HashTreeRoot() ([32]byte, error) {
	hh := ssz.DefaultHasherPool.Get()
	if err := c.HashTreeRootWith(hh); err != nil {
		ssz.DefaultHasherPool.Put(hh)
		return [32]byte{}, err
	}
	root, err := hh.HashRoot()
	ssz.DefaultHasherPool.Put(hh)
	return root, err
}

func (c *SingleAttestationIzar) HashTreeRootWith(hh *ssz.Hasher) (err error) {
	indx := hh.Index()
	// Field 0: CommitteeId
	if err := c.CommitteeId.HashTreeRootWith(hh); err != nil {
		return fmt.Errorf("CommitteeId: %w", err)
	}
	// Field 1: AttesterIndex
	if err := c.AttesterIndex.HashTreeRootWith(hh); err != nil {
		return fmt.Errorf("AttesterIndex: %w", err)
	}
	// Field 2: Data
	if err := c.Data.HashTreeRootWith(hh); err != nil {
		return fmt.Errorf("Data: %w", err)
	}
	// Field 3: Signature
	if len(c.Signature) != 2264 {
		return ssz.ErrBytesLength
	}
	hh.PutBytes(c.Signature)
	hh.Merkleize(indx)
	return nil
}

func (c *ValidatorIzar) SizeSSZ() int {
	size := 150

	return size
}

func (c *ValidatorIzar) MarshalSSZ() ([]byte, error) {
	buf := make([]byte, c.SizeSSZ())
	return c.MarshalSSZTo(buf[:0])
}

func (c *ValidatorIzar) MarshalSSZTo(dst []byte) ([]byte, error) {
	var err error

	// Field 0: Version
	if len(c.Version) != 1 {
		return nil, ssz.ErrBytesLength
	}
	dst = append(dst, c.Version...)

	// Field 1: PublicKey
	if len(c.PublicKey) != 40 {
		return nil, ssz.ErrBytesLength
	}
	dst = append(dst, c.PublicKey...)

	// Field 2: VrfRoot
	if len(c.VrfRoot) != 40 {
		return nil, ssz.ErrBytesLength
	}
	dst = append(dst, c.VrfRoot...)

	// Field 3: ExecutionAddress
	if len(c.ExecutionAddress) != 20 {
		return nil, ssz.ErrBytesLength
	}
	dst = append(dst, c.ExecutionAddress...)

	// Field 4: MaxEffectiveBalance
	dst = binary.LittleEndian.AppendUint64(dst, c.MaxEffectiveBalance)

	// Field 5: EffectiveBalance
	dst = binary.LittleEndian.AppendUint64(dst, c.EffectiveBalance)

	// Field 6: Slashed
	if c.Slashed {
		dst = append(dst, 1)
	} else {
		dst = append(dst, 0)
	}

	// Field 7: ActivationEligibilityEpoch
	if dst, err = c.ActivationEligibilityEpoch.MarshalSSZTo(dst); err != nil {
		return nil, fmt.Errorf("ActivationEligibilityEpoch: %w", err)
	}

	// Field 8: ActivationEpoch
	if dst, err = c.ActivationEpoch.MarshalSSZTo(dst); err != nil {
		return nil, fmt.Errorf("ActivationEpoch: %w", err)
	}

	// Field 9: ExitEpoch
	if dst, err = c.ExitEpoch.MarshalSSZTo(dst); err != nil {
		return nil, fmt.Errorf("ExitEpoch: %w", err)
	}

	// Field 10: WithdrawableEpoch
	if dst, err = c.WithdrawableEpoch.MarshalSSZTo(dst); err != nil {
		return nil, fmt.Errorf("WithdrawableEpoch: %w", err)
	}

	return dst, err
}

func (c *ValidatorIzar) UnmarshalSSZ(buf []byte) error {
	var err error
	size := uint64(len(buf))
	if size != 150 {
		return ssz.ErrSize
	}

	sszSlice0 := buf[0:1]      // c.Version
	sszSlice1 := buf[1:41]     // c.PublicKey
	sszSlice2 := buf[41:81]    // c.VrfRoot
	sszSlice3 := buf[81:101]   // c.ExecutionAddress
	sszSlice4 := buf[101:109]  // c.MaxEffectiveBalance
	sszSlice5 := buf[109:117]  // c.EffectiveBalance
	sszSlice6 := buf[117:118]  // c.Slashed
	sszSlice7 := buf[118:126]  // c.ActivationEligibilityEpoch
	sszSlice8 := buf[126:134]  // c.ActivationEpoch
	sszSlice9 := buf[134:142]  // c.ExitEpoch
	sszSlice10 := buf[142:150] // c.WithdrawableEpoch

	// Field 0: Version
	c.Version = make([]byte, 0, 1)
	c.Version = append(c.Version, sszSlice0...)

	// Field 1: PublicKey
	c.PublicKey = make([]byte, 0, 40)
	c.PublicKey = append(c.PublicKey, sszSlice1...)

	// Field 2: VrfRoot
	c.VrfRoot = make([]byte, 0, 40)
	c.VrfRoot = append(c.VrfRoot, sszSlice2...)

	// Field 3: ExecutionAddress
	c.ExecutionAddress = make([]byte, 0, 20)
	c.ExecutionAddress = append(c.ExecutionAddress, sszSlice3...)

	// Field 4: MaxEffectiveBalance
	c.MaxEffectiveBalance = binary.LittleEndian.Uint64(sszSlice4)

	// Field 5: EffectiveBalance
	c.EffectiveBalance = binary.LittleEndian.Uint64(sszSlice5)

	// Field 6: Slashed
	if sszSlice6[0] > 1 {
		return ssz.ErrInvalidSerialization
	}
	if sszSlice6[0] == 1 {
		c.Slashed = true
	} else {
		c.Slashed = false
	}

	// Field 7: ActivationEligibilityEpoch
	if err = c.ActivationEligibilityEpoch.UnmarshalSSZ(sszSlice7); err != nil {
		return fmt.Errorf("ActivationEligibilityEpoch: %w", err)
	}

	// Field 8: ActivationEpoch
	if err = c.ActivationEpoch.UnmarshalSSZ(sszSlice8); err != nil {
		return fmt.Errorf("ActivationEpoch: %w", err)
	}

	// Field 9: ExitEpoch
	if err = c.ExitEpoch.UnmarshalSSZ(sszSlice9); err != nil {
		return fmt.Errorf("ExitEpoch: %w", err)
	}

	// Field 10: WithdrawableEpoch
	if err = c.WithdrawableEpoch.UnmarshalSSZ(sszSlice10); err != nil {
		return fmt.Errorf("WithdrawableEpoch: %w", err)
	}
	return err
}

func (c *ValidatorIzar) HashTreeRoot() ([32]byte, error) {
	return c.ProgressiveHashTreeRoot()
}

func (c *ValidatorIzar) HashTreeRootWith(hh *ssz.Hasher) error {
	return c.ProgressiveHashTreeRootWith(hh)
}

var activeFieldsValidatorIzar = []byte{0b11111111, 0b00000111}

func (c *ValidatorIzar) ProgressiveHashTreeRoot() ([32]byte, error) {
	hh := ssz.DefaultHasherPool.Get()
	if err := c.ProgressiveHashTreeRootWith(hh); err != nil {
		ssz.DefaultHasherPool.Put(hh)
		return [32]byte{}, err
	}
	root, err := hh.HashRoot()
	ssz.DefaultHasherPool.Put(hh)
	return root, err
}

func (c *ValidatorIzar) ProgressiveHashTreeRootWith(hh *ssz.Hasher) (err error) {
	indx := hh.Index()
	// Position 0: Version
	if len(c.Version) != 1 {
		return ssz.ErrBytesLength
	}
	hh.PutBytes(c.Version)
	// Position 1: PublicKey
	if len(c.PublicKey) != 40 {
		return ssz.ErrBytesLength
	}
	hh.PutBytes(c.PublicKey)
	// Position 2: VrfRoot
	if len(c.VrfRoot) != 40 {
		return ssz.ErrBytesLength
	}
	hh.PutBytes(c.VrfRoot)
	// Position 3: ExecutionAddress
	if len(c.ExecutionAddress) != 20 {
		return ssz.ErrBytesLength
	}
	hh.PutBytes(c.ExecutionAddress)
	// Position 4: MaxEffectiveBalance
	hh.PutUint64(c.MaxEffectiveBalance)
	// Position 5: EffectiveBalance
	hh.PutUint64(c.EffectiveBalance)
	// Position 6: Slashed
	hh.PutBool(c.Slashed)
	// Position 7: ActivationEligibilityEpoch
	if err := c.ActivationEligibilityEpoch.HashTreeRootWith(hh); err != nil {
		return fmt.Errorf("ActivationEligibilityEpoch: %w", err)
	}
	// Position 8: ActivationEpoch
	if err := c.ActivationEpoch.HashTreeRootWith(hh); err != nil {
		return fmt.Errorf("ActivationEpoch: %w", err)
	}
	// Position 9: ExitEpoch
	if err := c.ExitEpoch.HashTreeRootWith(hh); err != nil {
		return fmt.Errorf("ExitEpoch: %w", err)
	}
	// Position 10: WithdrawableEpoch
	if err := c.WithdrawableEpoch.HashTreeRootWith(hh); err != nil {
		return fmt.Errorf("WithdrawableEpoch: %w", err)
	}
	hh.MerkleizeProgressiveWithActiveFields(indx, activeFieldsValidatorIzar)
	return nil
}
