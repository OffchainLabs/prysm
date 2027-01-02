package cache

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/ethereum/go-ethereum/common"
)

var (
	rootA = [32]byte{0xaa}
	rootB = [32]byte{0xbb}
	feeA  = primitives.ExecutionAddress{1}
	feeB  = primitives.ExecutionAddress{2}
)

func TestProposerPreferencesCache_AddGetHas(t *testing.T) {
	c := NewProposerPreferencesCache()
	slot := primitives.Slot(123)
	pref := ProposerPreference{
		DependentRoot:  rootA,
		ValidatorIndex: 7,
		FeeRecipient:   primitives.ExecutionAddress{1, 2, 3, 4},
		TargetGasLimit: 42,
	}

	require.Equal(t, false, c.Has(rootA, slot))
	require.Equal(t, true, c.Add(pref, slot))
	require.Equal(t, true, c.Has(rootA, slot))

	got, ok := c.Get(rootA, slot)
	require.Equal(t, true, ok)
	require.Equal(t, pref.ValidatorIndex, got.ValidatorIndex)
	require.Equal(t, pref.FeeRecipient, got.FeeRecipient)
	require.Equal(t, pref.TargetGasLimit, got.TargetGasLimit)
}

func TestProposerPreferencesCache_AddDuplicate(t *testing.T) {
	c := NewProposerPreferencesCache()
	slot := primitives.Slot(456)

	require.Equal(t, true, c.Add(ProposerPreference{DependentRoot: rootA, ValidatorIndex: 3, FeeRecipient: feeA, TargetGasLimit: 10}, slot))
	require.Equal(t, false, c.Add(ProposerPreference{DependentRoot: rootA, ValidatorIndex: 3, FeeRecipient: feeB, TargetGasLimit: 20}, slot))

	pref, ok := c.Get(rootA, slot)
	require.Equal(t, true, ok)
	require.Equal(t, feeA, pref.FeeRecipient)
	require.Equal(t, uint64(10), pref.TargetGasLimit)
}

func TestProposerPreferencesCache_DifferentBranchesSameSlot(t *testing.T) {
	c := NewProposerPreferencesCache()
	slot := primitives.Slot(456)

	require.Equal(t, true, c.Add(ProposerPreference{DependentRoot: rootA, ValidatorIndex: 3, FeeRecipient: feeA, TargetGasLimit: 10}, slot))
	require.Equal(t, true, c.Add(ProposerPreference{DependentRoot: rootB, ValidatorIndex: 5, FeeRecipient: feeB, TargetGasLimit: 20}, slot))

	prefA, ok := c.Get(rootA, slot)
	require.Equal(t, true, ok)
	require.Equal(t, primitives.ValidatorIndex(3), prefA.ValidatorIndex)
	require.DeepEqual(t, primitives.ExecutionAddress{1}, prefA.FeeRecipient)

	prefB, ok := c.Get(rootB, slot)
	require.Equal(t, true, ok)
	require.Equal(t, primitives.ValidatorIndex(5), prefB.ValidatorIndex)
	require.DeepEqual(t, primitives.ExecutionAddress{2}, prefB.FeeRecipient)
}

func TestProposerPreferencesCache_Clear(t *testing.T) {
	c := NewProposerPreferencesCache()
	slot := primitives.Slot(789)

	require.Equal(t, true, c.Add(ProposerPreference{DependentRoot: rootA, ValidatorIndex: 1, FeeRecipient: primitives.ExecutionAddress{1}, TargetGasLimit: 10}, slot))
	c.Clear()

	require.Equal(t, false, c.Has(rootA, slot))
	_, ok := c.Get(rootA, slot)
	require.Equal(t, false, ok)
}

func TestProposerPreferencesCache_PruneBefore(t *testing.T) {
	c := NewProposerPreferencesCache()

	require.Equal(t, true, c.Add(ProposerPreference{DependentRoot: rootA, ValidatorIndex: 1, FeeRecipient: primitives.ExecutionAddress{1}, TargetGasLimit: 10}, 10))
	require.Equal(t, true, c.Add(ProposerPreference{DependentRoot: rootA, ValidatorIndex: 2, FeeRecipient: primitives.ExecutionAddress{2}, TargetGasLimit: 11}, 11))
	require.Equal(t, true, c.Add(ProposerPreference{DependentRoot: rootA, ValidatorIndex: 3, FeeRecipient: primitives.ExecutionAddress{3}, TargetGasLimit: 12}, 12))

	c.PruneBefore(11)

	require.Equal(t, false, c.Has(rootA, 10))
	require.Equal(t, true, c.Has(rootA, 11))
	require.Equal(t, true, c.Has(rootA, 12))
}

func TestProposerPreferencesCache_SetAndDefault(t *testing.T) {
	c := NewProposerPreferencesCache()
	pref := ProposerPreference{
		ValidatorIndex: 9,
		FeeRecipient:   primitives.ExecutionAddress{0xde, 0xad},
		TargetGasLimit: 30_000_000,
	}

	_, ok := c.DefaultFor(9)
	require.Equal(t, false, ok)

	c.SetDefault(pref)
	got, ok := c.DefaultFor(9)
	require.Equal(t, true, ok)
	require.Equal(t, pref.ValidatorIndex, got.ValidatorIndex)
	require.Equal(t, pref.TargetGasLimit, got.TargetGasLimit)
	require.DeepEqual(t, pref.FeeRecipient, got.FeeRecipient)
}

func TestProposerPreferencesCache_SetOverwrites(t *testing.T) {
	c := NewProposerPreferencesCache()
	c.SetDefault(ProposerPreference{ValidatorIndex: 4, FeeRecipient: primitives.ExecutionAddress{1}, TargetGasLimit: 10})
	c.SetDefault(ProposerPreference{ValidatorIndex: 4, FeeRecipient: primitives.ExecutionAddress{2}, TargetGasLimit: 20})

	got, ok := c.DefaultFor(4)
	require.Equal(t, true, ok)
	require.DeepEqual(t, primitives.ExecutionAddress{2}, got.FeeRecipient)
	require.Equal(t, uint64(20), got.TargetGasLimit)
}

func TestProposerPreferencesCache_BestFor(t *testing.T) {
	slot := primitives.Slot(123)
	idx := primitives.ValidatorIndex(7)

	t.Run("total miss returns false", func(t *testing.T) {
		c := NewProposerPreferencesCache()
		_, ok := c.BestFor(rootA, slot, idx)
		require.Equal(t, false, ok)
	})

	t.Run("default-only fallback hits", func(t *testing.T) {
		c := NewProposerPreferencesCache()
		c.SetDefault(ProposerPreference{ValidatorIndex: idx, FeeRecipient: primitives.ExecutionAddress{0x01}})
		got, ok := c.BestFor(rootA, slot, idx)
		require.Equal(t, true, ok)
		require.Equal(t, primitives.ExecutionAddress{0x01}, got.FeeRecipient)
	})

	t.Run("branch-specific entry wins over default", func(t *testing.T) {
		c := NewProposerPreferencesCache()
		c.SetDefault(ProposerPreference{ValidatorIndex: idx, FeeRecipient: primitives.ExecutionAddress{0x01}})
		c.Add(ProposerPreference{DependentRoot: rootA, ValidatorIndex: idx, FeeRecipient: primitives.ExecutionAddress{0x02}}, slot)
		got, ok := c.BestFor(rootA, slot, idx)
		require.Equal(t, true, ok)
		require.Equal(t, primitives.ExecutionAddress{0x02}, got.FeeRecipient)
	})

	t.Run("branch-specific entry for wrong validator falls through to default", func(t *testing.T) {
		c := NewProposerPreferencesCache()
		c.SetDefault(ProposerPreference{ValidatorIndex: idx, FeeRecipient: primitives.ExecutionAddress{0x01}})
		c.Add(ProposerPreference{DependentRoot: rootA, ValidatorIndex: idx + 1, FeeRecipient: primitives.ExecutionAddress{0x99}}, slot)
		got, ok := c.BestFor(rootA, slot, idx)
		require.Equal(t, true, ok)
		require.Equal(t, primitives.ExecutionAddress{0x01}, got.FeeRecipient)
	})

	t.Run("different branch falls through to default", func(t *testing.T) {
		c := NewProposerPreferencesCache()
		c.SetDefault(ProposerPreference{ValidatorIndex: idx, FeeRecipient: primitives.ExecutionAddress{0x01}})
		c.Add(ProposerPreference{DependentRoot: rootB, ValidatorIndex: idx, FeeRecipient: primitives.ExecutionAddress{0x02}}, slot)
		got, ok := c.BestFor(rootA, slot, idx)
		require.Equal(t, true, ok)
		require.Equal(t, primitives.ExecutionAddress{0x01}, got.FeeRecipient)
	})
}

func TestProposerPreference_FeeRecipientOrDefault(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.DefaultFeeRecipient = common.Address([20]byte{'a'})
	params.OverrideBeaconConfig(cfg)

	t.Run("empty fee recipient returns configured default", func(t *testing.T) {
		val := &ProposerPreference{ValidatorIndex: 1}
		got := val.FeeRecipientOrDefault()
		require.Equal(t, params.BeaconConfig().DefaultFeeRecipient, common.BytesToAddress(got[:]))
	})

	t.Run("non-empty fee recipient returned as-is", func(t *testing.T) {
		preset := common.Address([20]byte{'b'})
		val := &ProposerPreference{ValidatorIndex: 1, FeeRecipient: primitives.ExecutionAddress(preset)}
		got := val.FeeRecipientOrDefault()
		require.Equal(t, preset, common.BytesToAddress(got[:]))
	})
}

func TestProposerPreference_GasLimitOr(t *testing.T) {
	t.Run("zero gas limit returns fallback", func(t *testing.T) {
		val := &ProposerPreference{ValidatorIndex: 1}
		require.Equal(t, uint64(30_000_000), val.GasLimitOr(30_000_000))
	})

	t.Run("non-zero gas limit returned as-is", func(t *testing.T) {
		val := &ProposerPreference{ValidatorIndex: 1, TargetGasLimit: 42}
		require.Equal(t, uint64(42), val.GasLimitOr(30_000_000))
	})
}

func TestProposerPreferencesCache_SignedSkipsXMSSSignatures(t *testing.T) {
	c := NewProposerPreferencesCache()
	bls := ProposerPreference{DependentRoot: [32]byte{0x01}, ValidatorIndex: 1, Signature: [96]byte{0x0a}}
	izar := ProposerPreference{DependentRoot: [32]byte{0x02}, ValidatorIndex: 2, XMSSSignature: []byte{0x0b}}
	require.Equal(t, true, c.Add(bls, 7))
	require.Equal(t, true, c.Add(izar, 7))

	signed := c.Signed(nil, nil)
	require.Equal(t, 1, len(signed))
	require.Equal(t, primitives.ValidatorIndex(1), signed[0].Message.ValidatorIndex)
	require.DeepEqual(t, bls.Signature[:], signed[0].Signature)

	got, ok := c.Get([32]byte{0x02}, 7)
	require.Equal(t, true, ok)
	require.DeepEqual(t, izar.XMSSSignature, got.XMSSSignature)
}
