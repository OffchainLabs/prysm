package das

import (
	"fmt"
	"math"
	"testing"

	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/time/slots"
)

// TestNeedSpanAt tests the needSpan.at() method for range checking.
func TestNeedSpanAt(t *testing.T) {
	cases := []struct {
		name     string
		span     NeedSpan
		slots    []primitives.Slot
		expected bool
	}{
		{
			name:     "within bounds",
			span:     NeedSpan{Begin: 100, End: 200},
			slots:    []primitives.Slot{101, 150, 199},
			expected: true,
		},
		{
			name:     "before begin / at end boundary (exclusive)",
			span:     NeedSpan{Begin: 100, End: 200},
			slots:    []primitives.Slot{99, 200, 201},
			expected: false,
		},
		{
			name:     "empty span (begin == end)",
			span:     NeedSpan{Begin: 100, End: 100},
			slots:    []primitives.Slot{100},
			expected: false,
		},
		{
			name:     "slot 0 with span starting at 0",
			span:     NeedSpan{Begin: 0, End: 100},
			slots:    []primitives.Slot{0},
			expected: true,
		},
	}

	for _, tc := range cases {
		for _, sl := range tc.slots {
			t.Run(fmt.Sprintf("%s at slot %d, ", tc.name, sl), func(t *testing.T) {
				result := tc.span.At(sl)
				require.Equal(t, tc.expected, result)
			})
		}
	}
}

// TestSyncEpochOffset tests the syncEpochOffset helper function.
func TestSyncEpochOffset(t *testing.T) {
	slotsPerEpoch := params.BeaconConfig().SlotsPerEpoch

	cases := []struct {
		name     string
		current  primitives.Slot
		subtract primitives.Epoch
		expected primitives.Slot
	}{
		{
			name:     "typical offset - 5 epochs back",
			current:  primitives.Slot(10000),
			subtract: 5,
			expected: primitives.Slot(10000 - 5*slotsPerEpoch),
		},
		{
			name:     "zero subtract returns current",
			current:  primitives.Slot(5000),
			subtract: 0,
			expected: primitives.Slot(5000),
		},
		{
			name:     "subtract 1 epoch from mid-range slot",
			current:  primitives.Slot(1000),
			subtract: 1,
			expected: primitives.Slot(1000 - slotsPerEpoch),
		},
		{
			name:     "offset equals current - underflow protection",
			current:  primitives.Slot(slotsPerEpoch),
			subtract: 1,
			expected: 1,
		},
		{
			name:     "offset exceeds current - underflow protection",
			current:  primitives.Slot(50),
			subtract: 1000,
			expected: 1,
		},
		{
			name:     "current very close to 0",
			current:  primitives.Slot(10),
			subtract: 1,
			expected: 1,
		},
		{
			name:     "subtract MaxSafeEpoch",
			current:  primitives.Slot(1000000),
			subtract: slots.MaxSafeEpoch(),
			expected: 1, // underflow protection
		},
		{
			name:     "result exactly at slot 1",
			current:  primitives.Slot(1 + slotsPerEpoch),
			subtract: 1,
			expected: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result := syncEpochOffset(tc.current, tc.subtract)
			require.Equal(t, tc.expected, result)
		})
	}
}

// TestSyncNeedsInitialize tests the syncNeeds.initialize() method.
func TestSyncNeedsInitialize(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	slotsPerEpoch := params.BeaconConfig().SlotsPerEpoch
	minBlobEpochs := params.BeaconConfig().MinEpochsForBlobsSidecarsRequest
	minColEpochs := params.BeaconConfig().MinEpochsForDataColumnSidecarsRequest
	denebSlot := slots.UnsafeEpochStart(params.BeaconConfig().DenebForkEpoch)
	fuluSlot := slots.UnsafeEpochStart(params.BeaconConfig().FuluForkEpoch)
	minSlots := slots.UnsafeEpochStart(primitives.Epoch(params.BeaconConfig().MinEpochsForBlockRequests))

	currentSlot := primitives.Slot(10000)
	currentFunc := func() primitives.Slot { return currentSlot }

	cases := []struct {
		invalidOldestFlag bool
		expectValidOldest bool
		oldestSlotFlagPtr *primitives.Slot
		blobRetentionFlag primitives.Epoch
		expectedBlob      primitives.Epoch
		expectedCol       primitives.Epoch
		name              string
		input             SyncNeeds
		current           func() primitives.Slot
	}{
		{
			name:              "basic initialization with no flags",
			expectValidOldest: false,
			expectedBlob:      minBlobEpochs,
			expectedCol:       minColEpochs,
			blobRetentionFlag: 0,
		},
		{
			name:              "blob retention flag less than spec minimum",
			blobRetentionFlag: minBlobEpochs - 1,
			expectValidOldest: false,
			expectedBlob:      minBlobEpochs,
			expectedCol:       minColEpochs,
		},
		{
			name:              "blob retention flag greater than spec minimum",
			blobRetentionFlag: minBlobEpochs + 10,
			expectValidOldest: false,
			expectedBlob:      minBlobEpochs + 10,
			expectedCol:       minBlobEpochs + 10,
		},
		{
			name:              "oldestSlotFlagPtr is nil",
			blobRetentionFlag: 0,
			oldestSlotFlagPtr: nil,
			expectValidOldest: false,
			expectedBlob:      minBlobEpochs,
			expectedCol:       minColEpochs,
		},
		{
			name:              "valid oldestSlotFlagPtr (earlier than spec minimum)",
			blobRetentionFlag: 0,
			oldestSlotFlagPtr: &denebSlot,
			expectValidOldest: true,
			expectedBlob:      minBlobEpochs,
			expectedCol:       minColEpochs,
			current: func() primitives.Slot {
				return fuluSlot + minSlots
			},
		},
		{
			name:              "invalid oldestSlotFlagPtr (later than spec minimum)",
			blobRetentionFlag: 0,
			oldestSlotFlagPtr: func() *primitives.Slot {
				// Make it way past the spec minimum
				slot := currentSlot - primitives.Slot(params.BeaconConfig().MinEpochsForBlockRequests-1)*slotsPerEpoch
				return &slot
			}(),
			expectValidOldest: false,
			expectedBlob:      minBlobEpochs,
			expectedCol:       minColEpochs,
			invalidOldestFlag: true,
		},
		{
			name:              "oldestSlotFlagPtr at boundary (exactly at spec minimum)",
			blobRetentionFlag: 0,
			oldestSlotFlagPtr: func() *primitives.Slot {
				slot := currentSlot - primitives.Slot(params.BeaconConfig().MinEpochsForBlockRequests)*slotsPerEpoch
				return &slot
			}(),
			expectValidOldest: false,
			expectedBlob:      minBlobEpochs,
			expectedCol:       minColEpochs,
			invalidOldestFlag: true,
		},
		{
			name:              "both blob retention flag and oldest slot set",
			blobRetentionFlag: minBlobEpochs + 5,
			current: func() primitives.Slot {
				return fuluSlot + minSlots
			},
			oldestSlotFlagPtr: func() *primitives.Slot {
				slot := primitives.Slot(100)
				return &slot
			}(),
			expectValidOldest: true,
			expectedBlob:      minBlobEpochs + 5,
			expectedCol:       minBlobEpochs + 5,
		},
		{
			name:              "zero blob retention uses spec minimum",
			blobRetentionFlag: 0,
			expectValidOldest: false,
			expectedBlob:      minBlobEpochs,
			expectedCol:       minColEpochs,
		},
		{
			name:              "large blob retention value",
			blobRetentionFlag: 5000,
			expectValidOldest: false,
			expectedBlob:      5000,
			expectedCol:       5000,
		},
		{
			name:              "regression for deneb start",
			blobRetentionFlag: 8212500,
			expectValidOldest: true,
			oldestSlotFlagPtr: &denebSlot,
			current: func() primitives.Slot {
				return fuluSlot + minSlots
			},
			expectedBlob: 8212500,
			expectedCol:  8212500,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.current == nil {
				tc.current = currentFunc
			}
			result, err := NewSyncNeeds(tc.current, tc.oldestSlotFlagPtr, nil, tc.blobRetentionFlag)
			require.NoError(t, err)

			// Check retention calculations
			require.Equal(t, tc.expectedBlob, result.blobRetention)
			require.Equal(t, tc.expectedCol, result.colRetention)

			if tc.invalidOldestFlag {
				require.IsNil(t, result.validOldestSlotPtr)
			} else {
				require.Equal(t, tc.oldestSlotFlagPtr, result.validOldestSlotPtr)
			}

			// Check blockRetention is always spec minimum
			require.Equal(t, primitives.Epoch(params.BeaconConfig().MinEpochsForBlockRequests), result.blockRetention)
			require.Equal(t, params.BeaconConfig().MinEpochsForBlockRequestsGloas(), result.blockRetentionGloas)
		})
	}
}

// TestSyncNeedsBlockSpan tests the syncNeeds.blockSpan() method.
func TestSyncNeedsBlockSpan(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	minBlockEpochs := params.BeaconConfig().MinEpochsForBlockRequests

	cases := []struct {
		name           string
		validOldest    *primitives.Slot
		blockRetention primitives.Epoch
		current        primitives.Slot
		expectedBegin  primitives.Slot
		expectedEnd    primitives.Slot
	}{
		{
			name:           "with validOldestSlotPtr set",
			validOldest:    func() *primitives.Slot { s := primitives.Slot(500); return &s }(),
			blockRetention: primitives.Epoch(minBlockEpochs),
			current:        10000,
			expectedBegin:  500,
			expectedEnd:    10000,
		},
		{
			name:           "without validOldestSlotPtr (nil)",
			validOldest:    nil,
			blockRetention: primitives.Epoch(minBlockEpochs),
			current:        10000,
			expectedBegin:  syncEpochOffset(10000, primitives.Epoch(minBlockEpochs)),
			expectedEnd:    10000,
		},
		{
			name:           "very low current slot",
			validOldest:    nil,
			blockRetention: primitives.Epoch(minBlockEpochs),
			current:        100,
			expectedBegin:  1, // underflow protection
			expectedEnd:    100,
		},
		{
			name:           "very high current slot",
			validOldest:    nil,
			blockRetention: primitives.Epoch(minBlockEpochs),
			current:        1000000,
			expectedBegin:  syncEpochOffset(1000000, primitives.Epoch(minBlockEpochs)),
			expectedEnd:    1000000,
		},
		{
			name:           "validOldestSlotPtr at boundary value",
			validOldest:    func() *primitives.Slot { s := primitives.Slot(1); return &s }(),
			blockRetention: primitives.Epoch(minBlockEpochs),
			current:        5000,
			expectedBegin:  1,
			expectedEnd:    5000,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sn := SyncNeeds{
				gloas:              math.MaxUint64,
				validOldestSlotPtr: tc.validOldest,
				blockRetention:     tc.blockRetention,
			}
			result := sn.blockSpan(tc.current)
			require.Equal(t, tc.expectedBegin, result.Begin)
			require.Equal(t, tc.expectedEnd, result.End)
		})
	}
}

// TestSyncNeedsCurrently tests the syncNeeds.currently() method.
func TestSyncNeedsCurrently(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	slotsPerEpoch := params.BeaconConfig().SlotsPerEpoch

	denebSlot := primitives.Slot(1000)
	fuluSlot := primitives.Slot(2000)

	cases := []struct {
		name           string
		current        primitives.Slot
		blobRetention  primitives.Epoch
		colRetention   primitives.Epoch
		blockRetention primitives.Epoch
		validOldest    *primitives.Slot
		// Expected block span
		expectBlockBegin primitives.Slot
		expectBlockEnd   primitives.Slot
		// Expected blob span
		expectBlobBegin primitives.Slot
		expectBlobEnd   primitives.Slot
		// Expected column span
		expectColBegin primitives.Slot
		expectColEnd   primitives.Slot
	}{
		{
			name:             "pre-Deneb - only blocks needed",
			current:          500,
			blobRetention:    10,
			colRetention:     10,
			blockRetention:   5,
			validOldest:      nil,
			expectBlockBegin: syncEpochOffset(500, 5),
			expectBlockEnd:   500,
			expectBlobBegin:  denebSlot, // adjusted to deneb
			expectBlobEnd:    fuluSlot,
			expectColBegin:   fuluSlot, // adjusted to fulu
			expectColEnd:     500,
		},
		{
			name:             "between Deneb and Fulu - blocks and blobs needed",
			current:          1500,
			blobRetention:    10,
			colRetention:     10,
			blockRetention:   5,
			validOldest:      nil,
			expectBlockBegin: syncEpochOffset(1500, 5),
			expectBlockEnd:   1500,
			expectBlobBegin:  max(syncEpochOffset(1500, 10), denebSlot),
			expectBlobEnd:    fuluSlot,
			expectColBegin:   fuluSlot, // adjusted to fulu
			expectColEnd:     1500,
		},
		{
			name:             "post-Fulu - all resources needed",
			current:          3000,
			blobRetention:    10,
			colRetention:     10,
			blockRetention:   5,
			validOldest:      nil,
			expectBlockBegin: syncEpochOffset(3000, 5),
			expectBlockEnd:   3000,
			expectBlobBegin:  max(syncEpochOffset(3000, 10), denebSlot),
			expectBlobEnd:    fuluSlot,
			expectColBegin:   max(syncEpochOffset(3000, 10), fuluSlot),
			expectColEnd:     3000,
		},
		{
			name:             "exactly at Deneb boundary",
			current:          denebSlot,
			blobRetention:    10,
			colRetention:     10,
			blockRetention:   5,
			validOldest:      nil,
			expectBlockBegin: syncEpochOffset(denebSlot, 5),
			expectBlockEnd:   denebSlot,
			expectBlobBegin:  denebSlot,
			expectBlobEnd:    fuluSlot,
			expectColBegin:   fuluSlot,
			expectColEnd:     denebSlot,
		},
		{
			name:             "exactly at Fulu boundary",
			current:          fuluSlot,
			blobRetention:    10,
			colRetention:     10,
			blockRetention:   5,
			validOldest:      nil,
			expectBlockBegin: syncEpochOffset(fuluSlot, 5),
			expectBlockEnd:   fuluSlot,
			expectBlobBegin:  max(syncEpochOffset(fuluSlot, 10), denebSlot),
			expectBlobEnd:    fuluSlot,
			expectColBegin:   fuluSlot,
			expectColEnd:     fuluSlot,
		},
		{
			name:             "small retention periods",
			current:          5000,
			blobRetention:    1,
			colRetention:     2,
			blockRetention:   1,
			validOldest:      nil,
			expectBlockBegin: syncEpochOffset(5000, 1),
			expectBlockEnd:   5000,
			expectBlobBegin:  max(syncEpochOffset(5000, 1), denebSlot),
			expectBlobEnd:    fuluSlot,
			expectColBegin:   max(syncEpochOffset(5000, 2), fuluSlot),
			expectColEnd:     5000,
		},
		{
			name:             "large retention periods",
			current:          10000,
			blobRetention:    100,
			colRetention:     100,
			blockRetention:   50,
			validOldest:      nil,
			expectBlockBegin: syncEpochOffset(10000, 50),
			expectBlockEnd:   10000,
			expectBlobBegin:  max(syncEpochOffset(10000, 100), denebSlot),
			expectBlobEnd:    fuluSlot,
			expectColBegin:   max(syncEpochOffset(10000, 100), fuluSlot),
			expectColEnd:     10000,
		},
		{
			name:             "with validOldestSlotPtr for blocks",
			current:          8000,
			blobRetention:    10,
			colRetention:     10,
			blockRetention:   5,
			validOldest:      func() *primitives.Slot { s := primitives.Slot(100); return &s }(),
			expectBlockBegin: 100,
			expectBlockEnd:   8000,
			expectBlobBegin:  max(syncEpochOffset(8000, 10), denebSlot),
			expectBlobEnd:    fuluSlot,
			expectColBegin:   max(syncEpochOffset(8000, 10), fuluSlot),
			expectColEnd:     8000,
		},
		{
			name:             "retention approaching current slot",
			current:          primitives.Slot(2000 + 5*slotsPerEpoch),
			blobRetention:    5,
			colRetention:     5,
			blockRetention:   3,
			validOldest:      nil,
			expectBlockBegin: syncEpochOffset(primitives.Slot(2000+5*slotsPerEpoch), 3),
			expectBlockEnd:   primitives.Slot(2000 + 5*slotsPerEpoch),
			expectBlobBegin:  max(syncEpochOffset(primitives.Slot(2000+5*slotsPerEpoch), 5), denebSlot),
			expectBlobEnd:    fuluSlot,
			expectColBegin:   max(syncEpochOffset(primitives.Slot(2000+5*slotsPerEpoch), 5), fuluSlot),
			expectColEnd:     primitives.Slot(2000 + 5*slotsPerEpoch),
		},
		{
			name:             "current just after Deneb",
			current:          denebSlot + 10,
			blobRetention:    10,
			colRetention:     10,
			blockRetention:   5,
			validOldest:      nil,
			expectBlockBegin: syncEpochOffset(denebSlot+10, 5),
			expectBlockEnd:   denebSlot + 10,
			expectBlobBegin:  denebSlot,
			expectBlobEnd:    fuluSlot,
			expectColBegin:   fuluSlot,
			expectColEnd:     denebSlot + 10,
		},
		{
			name:             "current just after Fulu",
			current:          fuluSlot + 10,
			blobRetention:    10,
			colRetention:     10,
			blockRetention:   5,
			validOldest:      nil,
			expectBlockBegin: syncEpochOffset(fuluSlot+10, 5),
			expectBlockEnd:   fuluSlot + 10,
			expectBlobBegin:  max(syncEpochOffset(fuluSlot+10, 10), denebSlot),
			expectBlobEnd:    fuluSlot,
			expectColBegin:   fuluSlot,
			expectColEnd:     fuluSlot + 10,
		},
		{
			name:             "blob retention would start before Deneb",
			current:          denebSlot + primitives.Slot(5*slotsPerEpoch),
			blobRetention:    100, // very large retention
			colRetention:     10,
			blockRetention:   5,
			validOldest:      nil,
			expectBlockBegin: syncEpochOffset(denebSlot+primitives.Slot(5*slotsPerEpoch), 5),
			expectBlockEnd:   denebSlot + primitives.Slot(5*slotsPerEpoch),
			expectBlobBegin:  denebSlot, // clamped to deneb
			expectBlobEnd:    fuluSlot,
			expectColBegin:   fuluSlot,
			expectColEnd:     denebSlot + primitives.Slot(5*slotsPerEpoch),
		},
		{
			name:             "column retention would start before Fulu",
			current:          fuluSlot + primitives.Slot(5*slotsPerEpoch),
			blobRetention:    10,
			colRetention:     100, // very large retention
			blockRetention:   5,
			validOldest:      nil,
			expectBlockBegin: syncEpochOffset(fuluSlot+primitives.Slot(5*slotsPerEpoch), 5),
			expectBlockEnd:   fuluSlot + primitives.Slot(5*slotsPerEpoch),
			expectBlobBegin:  max(syncEpochOffset(fuluSlot+primitives.Slot(5*slotsPerEpoch), 10), denebSlot),
			expectBlobEnd:    fuluSlot,
			expectColBegin:   fuluSlot, // clamped to fulu
			expectColEnd:     fuluSlot + primitives.Slot(5*slotsPerEpoch),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sn := SyncNeeds{
				current:            func() primitives.Slot { return tc.current },
				deneb:              denebSlot,
				fulu:               fuluSlot,
				gloas:              math.MaxUint64,
				validOldestSlotPtr: tc.validOldest,
				blockRetention:     tc.blockRetention,
				blobRetention:      tc.blobRetention,
				colRetention:       tc.colRetention,
			}

			result := sn.Currently()

			// Verify block span
			require.Equal(t, tc.expectBlockBegin, result.Block.Begin,
				"block.begin mismatch")
			require.Equal(t, tc.expectBlockEnd, result.Block.End,
				"block.end mismatch")

			// Verify blob span
			require.Equal(t, tc.expectBlobBegin, result.Blob.Begin,
				"blob.begin mismatch")
			require.Equal(t, tc.expectBlobEnd, result.Blob.End,
				"blob.end mismatch")

			// Verify column span
			require.Equal(t, tc.expectColBegin, result.Col.Begin,
				"col.begin mismatch")
			require.Equal(t, tc.expectColEnd, result.Col.End,
				"col.end mismatch")
		})
	}
}

// TestCurrentNeedsIntegration verifies the complete currentNeeds workflow.
func TestCurrentNeedsIntegration(t *testing.T) {
	params.SetupTestConfigCleanup(t)

	denebSlot := primitives.Slot(1000)
	fuluSlot := primitives.Slot(2000)

	cases := []struct {
		name          string
		current       primitives.Slot
		blobRetention primitives.Epoch
		colRetention  primitives.Epoch
		testSlots     []primitives.Slot
		expectBlockAt []bool
		expectBlobAt  []bool
		expectColAt   []bool
	}{
		{
			name:          "pre-Deneb slot - only blocks",
			current:       500,
			blobRetention: 10,
			colRetention:  10,
			testSlots:     []primitives.Slot{100, 250, 499, 500, 1000, 2000},
			expectBlockAt: []bool{true, true, true, false, false, false},
			expectBlobAt:  []bool{false, false, false, false, true, false},
			expectColAt:   []bool{false, false, false, false, false, false},
		},
		{
			name:          "between Deneb and Fulu - blocks and blobs",
			current:       1500,
			blobRetention: 10,
			colRetention:  10,
			testSlots:     []primitives.Slot{500, 1000, 1200, 1499, 1500, 2000},
			expectBlockAt: []bool{true, true, true, true, false, false},
			expectBlobAt:  []bool{false, false, true, true, true, false},
			expectColAt:   []bool{false, false, false, false, false, false},
		},
		{
			name:          "post-Fulu - all resources",
			current:       3000,
			blobRetention: 10,
			colRetention:  10,
			testSlots:     []primitives.Slot{1000, 1500, 2000, 2500, 2999, 3000},
			expectBlockAt: []bool{true, true, true, true, true, false},
			expectBlobAt:  []bool{false, false, false, false, false, false},
			expectColAt:   []bool{false, false, false, false, true, false},
		},
		{
			name:          "at Deneb boundary",
			current:       denebSlot,
			blobRetention: 5,
			colRetention:  5,
			testSlots:     []primitives.Slot{500, 999, 1000, 1500, 2000},
			expectBlockAt: []bool{true, true, false, false, false},
			expectBlobAt:  []bool{false, false, true, true, false},
			expectColAt:   []bool{false, false, false, false, false},
		},
		{
			name:          "at Fulu boundary",
			current:       fuluSlot,
			blobRetention: 5,
			colRetention:  5,
			testSlots:     []primitives.Slot{1000, 1500, 1999, 2000, 2001},
			expectBlockAt: []bool{true, true, true, false, false},
			expectBlobAt:  []bool{false, false, true, false, false},
			expectColAt:   []bool{false, false, false, false, false},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sn := SyncNeeds{
				current:        func() primitives.Slot { return tc.current },
				deneb:          denebSlot,
				fulu:           fuluSlot,
				gloas:          math.MaxUint64,
				blockRetention: 100,
				blobRetention:  tc.blobRetention,
				colRetention:   tc.colRetention,
			}

			cn := sn.Currently()

			// Verify block.end == current
			require.Equal(t, tc.current, cn.Block.End, "block.end should equal current")

			// Verify blob.end == fulu
			require.Equal(t, fuluSlot, cn.Blob.End, "blob.end should equal fulu")

			// Verify col.end == current
			require.Equal(t, tc.current, cn.Col.End, "col.end should equal current")

			// Test each slot
			for i, slot := range tc.testSlots {
				require.Equal(t, tc.expectBlockAt[i], cn.Block.At(slot),
					"block.at(%d) mismatch at index %d", slot, i)
				require.Equal(t, tc.expectBlobAt[i], cn.Blob.At(slot),
					"blob.at(%d) mismatch at index %d", slot, i)
				require.Equal(t, tc.expectColAt[i], cn.Col.At(slot),
					"col.at(%d) mismatch at index %d", slot, i)
			}
		})
	}
}

// TestNewSyncNeedsUnscheduledForks covers configs that leave later forks at the far-future
// epoch, like the e2e config: the fork slots must clamp instead of overflowing.
func TestNewSyncNeedsUnscheduledForks(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.FuluForkEpoch = math.MaxUint64
	cfg.GloasForkEpoch = math.MaxUint64
	params.OverrideBeaconConfig(cfg)

	current := primitives.Slot(10_000_000) // well past the mainnet Deneb fork slot
	sn, err := NewSyncNeeds(func() primitives.Slot { return current }, nil, nil, 0)
	require.NoError(t, err)
	cn := sn.Currently()
	// Neither fork is reachable, so no slot needs columns or envelopes.
	require.Equal(t, false, cn.Col.At(current))
	require.Equal(t, false, cn.Env.At(current))
	// Blobs are still needed inside the retention window because the blob era never ended.
	require.Equal(t, true, cn.Blob.At(current))
}

// TestSyncNeedsCurrentlyEnv tests the Env span used by envelope backfill.
func TestSyncNeedsCurrentlyEnv(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	minBlockEpochs := params.BeaconConfig().MinEpochsForBlockRequestsGloas()

	overrideGloas := func(t *testing.T, e primitives.Epoch) {
		cfg := params.BeaconConfig().Copy()
		cfg.GloasForkEpoch = e
		params.OverrideBeaconConfig(cfg)
	}

	t.Run("young network saturates at slot 1", func(t *testing.T) {
		overrideGloas(t, 0)
		current := primitives.Slot(10) // well inside the retention window
		sn, err := NewSyncNeeds(func() primitives.Slot { return current }, nil, nil, 0)
		require.NoError(t, err)
		cn := sn.Currently()
		// Begin = max(gloasStart=0, syncEpochOffset floor) = max(0, 1) = 1.
		require.Equal(t, primitives.Slot(1), cn.Env.Begin)
		require.Equal(t, current, cn.Env.End)
		require.Equal(t, false, cn.Env.At(0)) // genesis never expects an envelope
		require.Equal(t, true, cn.Env.At(1))
	})

	t.Run("mid-epoch parity with syncEpochOffset", func(t *testing.T) {
		overrideGloas(t, 0)
		// A mid-epoch current slot: the floor must match block-retention arithmetic exactly.
		current := slots.UnsafeEpochStart(minBlockEpochs+5) + 7
		sn, err := NewSyncNeeds(func() primitives.Slot { return current }, nil, nil, 0)
		require.NoError(t, err)
		cn := sn.Currently()
		require.Equal(t, syncEpochOffset(current, minBlockEpochs), cn.Env.Begin)
		require.Equal(t, current, cn.Env.End)
	})

	t.Run("gloas fork floor dominates when above retention floor", func(t *testing.T) {
		gloasEpoch := primitives.Epoch(100)
		overrideGloas(t, gloasEpoch)
		current := slots.UnsafeEpochStart(gloasEpoch + 2)
		sn, err := NewSyncNeeds(func() primitives.Slot { return current }, nil, nil, 0)
		require.NoError(t, err)
		cn := sn.Currently()
		require.Equal(t, slots.UnsafeEpochStart(gloasEpoch), cn.Env.Begin)
		require.Equal(t, false, cn.Env.At(slots.UnsafeEpochStart(gloasEpoch)-1))
		require.Equal(t, true, cn.Env.At(slots.UnsafeEpochStart(gloasEpoch)))
	})

	t.Run("env never inherits the backfill-oldest-slot flag", func(t *testing.T) {
		overrideGloas(t, 0)
		current := slots.UnsafeEpochStart(minBlockEpochs + 10)
		oldest := primitives.Slot(1)
		sn, err := NewSyncNeeds(func() primitives.Slot { return current }, &oldest, nil, 0)
		require.NoError(t, err)
		cn := sn.Currently()
		require.Equal(t, oldest, cn.Block.Begin) // block span honors the archival flag
		require.Equal(t, syncEpochOffset(current, minBlockEpochs), cn.Env.Begin)
		require.NotEqual(t, cn.Block.Begin, cn.Env.Begin)
	})

	t.Run("unscheduled gloas fork yields an empty window", func(t *testing.T) {
		overrideGloas(t, primitives.Epoch(math.MaxUint64))
		current := slots.UnsafeEpochStart(minBlockEpochs + 10)
		sn, err := NewSyncNeeds(func() primitives.Slot { return current }, nil, nil, 0)
		require.NoError(t, err)
		cn := sn.Currently()
		require.Equal(t, false, cn.Env.At(current-1))
		require.Equal(t, false, cn.Env.At(1))
	})
}

// The archive origin is a hard floor, unlike --backfill-oldest-slot.
func TestSyncNeeds_ArchiveOriginTakesPrecedence(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	slotsPerEpoch := params.BeaconConfig().SlotsPerEpoch
	current := func() primitives.Slot { return 10 * slotsPerEpoch }

	archiveOrigin := primitives.Slot(2 * slotsPerEpoch)
	oldest := primitives.Slot(5 * slotsPerEpoch)

	// On a young chain the spec minimum collapses to slot 1, so --backfill-oldest-slot alone is ignored.
	withoutArchive, err := NewSyncNeeds(current, &oldest, nil, 0)
	require.NoError(t, err)
	require.IsNil(t, withoutArchive.validOldestSlotPtr)
	require.Equal(t, primitives.Slot(1), withoutArchive.Currently().Block.Begin)

	// The archive origin is honored regardless, and outranks the flag.
	sn, err := NewSyncNeeds(current, &oldest, &archiveOrigin, 0)
	require.NoError(t, err)
	needs := sn.Currently()
	require.Equal(t, archiveOrigin, needs.Block.Begin)
	require.Equal(t, current(), needs.Block.End)
	require.Equal(t, false, needs.Block.At(archiveOrigin-1))
	require.Equal(t, true, needs.Block.At(archiveOrigin))
}

// Slot 0 must never be requested: the genesis block has no valid proposer signature.
func TestSyncNeeds_ArchiveOriginAtGenesisClampsToSlotOne(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	current := func() primitives.Slot { return 10 * params.BeaconConfig().SlotsPerEpoch }
	origin := primitives.Slot(0)

	sn, err := NewSyncNeeds(current, nil, &origin, 0)
	require.NoError(t, err)
	require.Equal(t, primitives.Slot(1), sn.Currently().Block.Begin)
}

func TestSyncNeedsBlockRetentionAtGloas(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	preGloas := primitives.Epoch(cfg.MinEpochsForBlockRequests)
	postGloas := cfg.MinEpochsForBlockRequestsGloas()
	require.Equal(t, true, postGloas < preGloas)
	gloasEpoch := preGloas + 1000
	cfg.GloasForkEpoch = gloasEpoch
	params.OverrideBeaconConfig(cfg)
	gloasSlot := slots.UnsafeEpochStart(gloasEpoch)

	current := gloasSlot - 1
	sn, err := NewSyncNeeds(func() primitives.Slot { return current }, nil, nil, 0)
	require.NoError(t, err)
	require.Equal(t, preGloas, sn.blockRetentionAt(current))
	require.Equal(t, syncEpochOffset(current, preGloas), sn.Currently().Block.Begin)

	current = gloasSlot
	require.Equal(t, postGloas, sn.blockRetentionAt(current))
	cn := sn.Currently()
	require.Equal(t, syncEpochOffset(current, postGloas), cn.Block.Begin)
	require.Equal(t, false, cn.Block.At(syncEpochOffset(current, preGloas)))
	require.Equal(t, gloasSlot, cn.Env.Begin)

	current = slots.UnsafeEpochStart(gloasEpoch+postGloas+10) + 3
	cn = sn.Currently()
	require.Equal(t, syncEpochOffset(current, postGloas), cn.Block.Begin)
	require.Equal(t, cn.Block.Begin, cn.Env.Begin)
}

func TestNewSyncNeedsOldestSlotFlagAtGloas(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	preGloas := primitives.Epoch(cfg.MinEpochsForBlockRequests)
	postGloas := cfg.MinEpochsForBlockRequestsGloas()
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)

	current := slots.UnsafeEpochStart(preGloas + 100)
	between := syncEpochOffset(current, preGloas) + 1
	require.Equal(t, true, between < syncEpochOffset(current, postGloas))
	sn, err := NewSyncNeeds(func() primitives.Slot { return current }, &between, nil, 0)
	require.NoError(t, err)
	require.Equal(t, &between, sn.validOldestSlotPtr)
	require.Equal(t, between, sn.Currently().Block.Begin)

	tooRecent := syncEpochOffset(current, postGloas) + 1
	sn, err = NewSyncNeeds(func() primitives.Slot { return current }, &tooRecent, nil, 0)
	require.NoError(t, err)
	require.IsNil(t, sn.validOldestSlotPtr)
	require.Equal(t, syncEpochOffset(current, postGloas), sn.Currently().Block.Begin)
}
