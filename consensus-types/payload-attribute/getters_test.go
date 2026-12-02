package payloadattribute

import (
	"testing"

	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

func TestPayloadAttributeGetters(t *testing.T) {
	tests := []struct {
		name string
		tc   func(t *testing.T)
	}{
		{
			name: "Get version",
			tc: func(t *testing.T) {
				a := EmptyWithVersion(version.Capella)
				require.Equal(t, version.Capella, a.Version())
			},
		},
		{
			name: "Get prev randao",
			tc: func(t *testing.T) {
				r := []byte{1, 2, 3}
				a, err := New(&enginev1.PayloadAttributes{PrevRandao: r})
				require.NoError(t, err)
				require.DeepEqual(t, r, a.PrevRandao())
			},
		},
		{
			name: "Get suggested fee recipient",
			tc: func(t *testing.T) {
				r := []byte{4, 5, 6}
				a, err := New(&enginev1.PayloadAttributes{SuggestedFeeRecipient: r})
				require.NoError(t, err)
				require.DeepEqual(t, r, a.SuggestedFeeRecipient())
			},
		},
		{
			name: "Get timestamp",
			tc: func(t *testing.T) {
				r := uint64(123)
				a, err := New(&enginev1.PayloadAttributes{Timestamp: r})
				require.NoError(t, err)
				require.Equal(t, r, a.Timestamp())
			},
		},
		{
			name: "Get withdrawals (bellatrix)",
			tc: func(t *testing.T) {
				a := EmptyWithVersion(version.Bellatrix)
				_, err := a.Withdrawals()
				require.ErrorContains(t, "Withdrawals is not supported for bellatrix: unsupported getter", err)
			},
		},
		{
			name: "Get withdrawals (capella)",
			tc: func(t *testing.T) {
				wd := []*enginev1.Withdrawal{{Index: 1}, {Index: 2}, {Index: 3}}
				a, err := New(&enginev1.PayloadAttributesV2{Withdrawals: wd})
				require.NoError(t, err)
				got, err := a.Withdrawals()
				require.NoError(t, err)
				require.DeepEqual(t, wd, got)
			},
		},
		{
			name: "Get withdrawals (deneb)",
			tc: func(t *testing.T) {
				wd := []*enginev1.Withdrawal{{Index: 1}, {Index: 2}, {Index: 3}}
				a, err := New(&enginev1.PayloadAttributesV3{Withdrawals: wd})
				require.NoError(t, err)
				got, err := a.Withdrawals()
				require.NoError(t, err)
				require.DeepEqual(t, wd, got)
			},
		},
		{
			name: "Get PbBellatrix (bad version)",
			tc: func(t *testing.T) {
				a, err := New(&enginev1.PayloadAttributes{})
				require.NoError(t, err)
				_, err = a.PbV2()
				require.ErrorContains(t, "PbV2 is not supported for bellatrix: unsupported getter", err)
			},
		},
		{
			name: "Get PbCapella (bad version)",
			tc: func(t *testing.T) {
				a, err := New(&enginev1.PayloadAttributesV2{})
				require.NoError(t, err)
				_, err = a.PbV1()
				require.ErrorContains(t, "PbV1 is not supported for capella: unsupported getter", err)
			},
		},
		{
			name: "Get PbBellatrix (nil)",
			tc: func(t *testing.T) {
				a, err := New(&enginev1.PayloadAttributes{})
				require.NoError(t, err)
				got, err := a.PbV1()
				require.NoError(t, err)
				require.Equal(t, (*enginev1.PayloadAttributes)(nil), got)
			},
		},
		{
			name: "Get PbCapella (nil)",
			tc: func(t *testing.T) {
				a, err := New(&enginev1.PayloadAttributesV2{})
				require.NoError(t, err)
				got, err := a.PbV2()
				require.NoError(t, err)
				require.Equal(t, (*enginev1.PayloadAttributesV2)(nil), got)
			},
		},
		{
			name: "Get PbBellatrix",
			tc: func(t *testing.T) {
				p := &enginev1.PayloadAttributes{
					Timestamp:             1,
					PrevRandao:            []byte{1, 2, 3},
					SuggestedFeeRecipient: []byte{4, 5, 6},
				}
				a, err := New(p)
				require.NoError(t, err)
				got, err := a.PbV1()
				require.NoError(t, err)
				require.DeepEqual(t, p, got)
			},
		},
		{
			name: "Get PbCapella",
			tc: func(t *testing.T) {
				p := &enginev1.PayloadAttributesV2{
					Timestamp:             1,
					PrevRandao:            []byte{1, 2, 3},
					SuggestedFeeRecipient: []byte{4, 5, 6},
					Withdrawals:           []*enginev1.Withdrawal{{Index: 1}, {Index: 2}, {Index: 3}},
				}
				a, err := New(p)
				require.NoError(t, err)
				got, err := a.PbV2()
				require.NoError(t, err)
				require.DeepEqual(t, p, got)
			},
		},
		{
			name: "Get PbDeneb",
			tc: func(t *testing.T) {
				p := &enginev1.PayloadAttributesV3{
					Timestamp:             1,
					PrevRandao:            []byte{1, 2, 3},
					SuggestedFeeRecipient: []byte{4, 5, 6},
					Withdrawals:           []*enginev1.Withdrawal{{Index: 1}, {Index: 2}, {Index: 3}},
					ParentBeaconBlockRoot: []byte{'a'},
				}
				a, err := New(p)
				require.NoError(t, err)
				got, err := a.PbV3()
				require.NoError(t, err)
				require.DeepEqual(t, p, got)
			},
		},
		{
			name: "Get PbDeneb (bad version)",
			tc: func(t *testing.T) {
				a, err := New(&enginev1.PayloadAttributesV2{})
				require.NoError(t, err)
				_, err = a.PbV3()
				require.ErrorContains(t, "PbV3 is not supported for capella: unsupported getter", err)
			},
		},
		{
			name: "Get PbDeneb (nil)",
			tc: func(t *testing.T) {
				a, err := New(&enginev1.PayloadAttributesV3{})
				require.NoError(t, err)
				got, err := a.PbV3()
				require.NoError(t, err)
				require.Equal(t, (*enginev1.PayloadAttributesV3)(nil), got)
			},
		},
		{
			name: "Get PbDeneb on pbv2 will fail",
			tc: func(t *testing.T) {
				p := &enginev1.PayloadAttributesV3{
					Timestamp:             1,
					PrevRandao:            []byte{1, 2, 3},
					SuggestedFeeRecipient: []byte{4, 5, 6},
					Withdrawals:           []*enginev1.Withdrawal{{Index: 1}, {Index: 2}, {Index: 3}},
					ParentBeaconBlockRoot: []byte{'a'},
				}
				a, err := New(p)
				require.NoError(t, err)
				_, err = a.PbV2()
				require.ErrorContains(t, "PbV2 is not supported for deneb", err)
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, test.tc)
	}
}

func TestIsEmpty(t *testing.T) {
	tests := []struct {
		name  string
		a     Attributer
		empty bool
	}{
		{
			name:  "Empty V1",
			a:     EmptyWithVersion(version.Bellatrix),
			empty: true,
		},
		{
			name:  "Empty V2",
			a:     EmptyWithVersion(version.Capella),
			empty: true,
		},
		{
			name:  "Empty V3",
			a:     EmptyWithVersion(version.Deneb),
			empty: true,
		},
		{
			name: "non empty prevrandao",
			a: &data{
				version:    version.Bellatrix,
				prevRandao: []byte{0x01},
			},
			empty: false,
		},
		{
			name: "non zero Timestamps",
			a: &data{
				version:   version.Bellatrix,
				timeStamp: 1,
			},
			empty: false,
		},
		{
			name: "non empty fee recipient",
			a: &data{
				version:               version.Bellatrix,
				suggestedFeeRecipient: []byte{0x01},
			},
			empty: false,
		},
		{
			name: "non empty withdrawals",
			a: &data{
				version:     version.Capella,
				withdrawals: make([]*enginev1.Withdrawal, 1),
			},
			empty: false,
		},
		{
			name: "non empty parent block root",
			a: &data{
				version:               version.Deneb,
				parentBeaconBlockRoot: []byte{0x01},
			},
			empty: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.empty, tt.a.IsEmpty())
		})
	}
}

func TestHeze(t *testing.T) {
	v5 := &enginev1.PayloadAttributesV5{
		Timestamp:             1,
		PrevRandao:            []byte{2},
		SuggestedFeeRecipient: []byte{3},
		Withdrawals:           []*enginev1.Withdrawal{{Index: 4}},
		ParentBeaconBlockRoot: []byte{5},
		SlotNumber:            6,
		TargetGasLimit:        7,
		InclusionLists: []*enginev1.InclusionListTransactions{
			{Transactions: [][]byte{{8}, {9, 10}}},
			{Transactions: [][]byte{}},
			{Transactions: [][]byte{{11}}},
		},
	}
	t.Run("New", func(t *testing.T) {
		a, err := New(v5)
		require.NoError(t, err)
		require.Equal(t, version.Heze, a.Version())
		require.DeepEqual(t, [][][]byte{{{8}, {9, 10}}, {}, {{11}}}, a.InclusionLists())
	})
	t.Run("PbV5", func(t *testing.T) {
		a, err := New(v5)
		require.NoError(t, err)
		got, err := a.PbV5()
		require.NoError(t, err)
		require.DeepEqual(t, v5, got)
	})
	t.Run("PbV4 drops the inclusion list", func(t *testing.T) {
		a, err := New(v5)
		require.NoError(t, err)
		got, err := a.PbV4()
		require.NoError(t, err)
		require.Equal(t, v5.SlotNumber, got.SlotNumber)
	})
	t.Run("PbV5 before Heze", func(t *testing.T) {
		_, err := EmptyWithVersion(version.Gloas).PbV5()
		require.ErrorContains(t, "PbV5 is not supported for gloas", err)
	})
	t.Run("InclusionLists is a copy", func(t *testing.T) {
		a, err := New(v5)
		require.NoError(t, err)
		a.InclusionLists()[0][0][0] = 0xff
		require.Equal(t, byte(8), a.InclusionLists()[0][0][0])
	})
	t.Run("PbV5 copies the inclusion lists", func(t *testing.T) {
		a, err := New(v5)
		require.NoError(t, err)
		got, err := a.PbV5()
		require.NoError(t, err)
		got.InclusionLists[0].Transactions[0][0] = 0xff
		require.Equal(t, byte(8), a.InclusionLists()[0][0][0])
	})
	t.Run("EmptyWithVersion", func(t *testing.T) {
		a := EmptyWithVersion(version.Heze)
		require.Equal(t, version.Heze, a.Version())
		require.Equal(t, true, a.IsEmpty())
		got, err := a.PbV5()
		require.NoError(t, err)
		require.Equal(t, true, got == nil)
		require.Equal(t, 0, len(a.InclusionLists()))
	})
}
