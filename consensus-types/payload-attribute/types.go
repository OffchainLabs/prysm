package payloadattribute

import (
	"github.com/OffchainLabs/go-bitfield"
	field_params "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/pkg/errors"
)

var (
	_ = Attributer(&data{})
)

type data struct {
	version               int
	timeStamp             uint64
	prevRandao            []byte
	suggestedFeeRecipient []byte
	withdrawals           []*enginev1.Withdrawal
	parentBeaconBlockRoot []byte
	slotNumber            uint64
	targetGasLimit        uint64
	inclusionLists        [][][]byte
}

var (
	errNilPayloadAttribute         = errors.New("received nil payload attribute")
	errUnsupportedPayloadAttribute = errors.New("unsupported payload attribute")
	errNoParentRoot                = errors.New("parent root is empty")
)

// New returns a new payload attribute with the given input object.
func New(i any) (Attributer, error) {
	switch a := i.(type) {
	case nil:
		return nil, blocks.ErrNilObject
	case *enginev1.PayloadAttributes:
		return initPayloadAttributeFromV1(a)
	case *enginev1.PayloadAttributesV2:
		return initPayloadAttributeFromV2(a)
	case *enginev1.PayloadAttributesV3:
		return initPayloadAttributeFromV3(a)
	case *enginev1.PayloadAttributesV4:
		return initPayloadAttributeFromV4(a)
	case *enginev1.PayloadAttributesV5:
		return initPayloadAttributeFromV5(a)
	default:
		return nil, errors.Wrapf(errUnsupportedPayloadAttribute, "unable to create payload attribute from type %T", i)
	}
}

// EmptyWithVersion returns an empty payload attribute with the given version.
func EmptyWithVersion(version int) Attributer {
	return &data{
		version: version,
	}
}

func initPayloadAttributeFromV1(a *enginev1.PayloadAttributes) (Attributer, error) {
	if a == nil {
		return nil, errNilPayloadAttribute
	}

	return &data{
		version:               version.Bellatrix,
		prevRandao:            a.PrevRandao,
		timeStamp:             a.Timestamp,
		suggestedFeeRecipient: a.SuggestedFeeRecipient,
	}, nil
}

func initPayloadAttributeFromV2(a *enginev1.PayloadAttributesV2) (Attributer, error) {
	if a == nil {
		return nil, errNilPayloadAttribute
	}

	return &data{
		version:               version.Capella,
		prevRandao:            a.PrevRandao,
		timeStamp:             a.Timestamp,
		suggestedFeeRecipient: a.SuggestedFeeRecipient,
		withdrawals:           a.Withdrawals,
	}, nil
}

func initPayloadAttributeFromV3(a *enginev1.PayloadAttributesV3) (Attributer, error) {
	if a == nil {
		return nil, errNilPayloadAttribute
	}

	return &data{
		version:               version.Deneb,
		prevRandao:            a.PrevRandao,
		timeStamp:             a.Timestamp,
		suggestedFeeRecipient: a.SuggestedFeeRecipient,
		withdrawals:           a.Withdrawals,
		parentBeaconBlockRoot: a.ParentBeaconBlockRoot,
	}, nil
}

func initPayloadAttributeFromV4(a *enginev1.PayloadAttributesV4) (Attributer, error) {
	if a == nil {
		return nil, errNilPayloadAttribute
	}

	return &data{
		version:               version.Gloas,
		prevRandao:            a.PrevRandao,
		timeStamp:             a.Timestamp,
		suggestedFeeRecipient: a.SuggestedFeeRecipient,
		withdrawals:           a.Withdrawals,
		parentBeaconBlockRoot: a.ParentBeaconBlockRoot,
		slotNumber:            a.SlotNumber,
		targetGasLimit:        a.TargetGasLimit,
	}, nil
}

func initPayloadAttributeFromV5(a *enginev1.PayloadAttributesV5) (Attributer, error) {
	if a == nil {
		return nil, errNilPayloadAttribute
	}

	var inclusionLists [][][]byte
	if a.InclusionLists != nil {
		inclusionLists = make([][][]byte, len(a.InclusionLists))
		for i, il := range a.InclusionLists {
			inclusionLists[i] = il.GetTransactions()
		}
	}
	return &data{
		version:               version.Heze,
		prevRandao:            a.PrevRandao,
		timeStamp:             a.Timestamp,
		suggestedFeeRecipient: a.SuggestedFeeRecipient,
		withdrawals:           a.Withdrawals,
		parentBeaconBlockRoot: a.ParentBeaconBlockRoot,
		slotNumber:            a.SlotNumber,
		targetGasLimit:        a.TargetGasLimit,
		inclusionLists:        inclusionLists,
	}, nil
}

// EventData holds the values for a PayloadAttributes event.
type EventData struct {
	ProposerIndex      primitives.ValidatorIndex
	ProposalSlot       primitives.Slot
	ParentBlockNumber  uint64
	ParentBlockHash    []byte
	SafeBlockHash      []byte
	FinalizedBlockHash []byte
	Attributer         Attributer
	HeadBlock          interfaces.ReadOnlySignedBeaconBlock
	HeadRoot           [field_params.RootLength]byte
	InclusionListBits  bitfield.Bitvector16 // Set from Heze
}
