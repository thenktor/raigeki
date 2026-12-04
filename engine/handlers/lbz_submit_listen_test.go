package handlers

import (
	"testing"

	"github.com/google/uuid"
)

func TestArtistMbzIDsFromTrackMeta(t *testing.T) {
	a := uuid.MustParse("a74b1b7f-71a5-4011-9441-d0b5e4122711")
	b := uuid.MustParse("69158f97-4c07-4c4e-baf8-4e4ab1ed666e")

	tests := []struct {
		name string
		meta LbzTrackMeta
		want []uuid.UUID
	}{
		{
			name: "additional_info only",
			meta: LbzTrackMeta{
				AdditionalInfo: LbzAdditionalInfo{ArtistMBIDs: []string{a.String()}},
			},
			want: []uuid.UUID{a},
		},
		{
			name: "legacy mbid_mapping only",
			meta: LbzTrackMeta{
				MBIDMapping: LbzMBIDMapping{ArtistMBIDs: []string{b.String()}},
			},
			want: []uuid.UUID{b},
		},
		{
			name: "additional_info wins when both are set",
			meta: LbzTrackMeta{
				AdditionalInfo: LbzAdditionalInfo{ArtistMBIDs: []string{a.String()}},
				MBIDMapping:    LbzMBIDMapping{ArtistMBIDs: []string{b.String()}},
			},
			want: []uuid.UUID{a},
		},
		{
			name: "invalid entries are skipped",
			meta: LbzTrackMeta{
				AdditionalInfo: LbzAdditionalInfo{ArtistMBIDs: []string{"not-a-uuid", ""}},
				MBIDMapping:    LbzMBIDMapping{ArtistMBIDs: []string{b.String(), "nope"}},
			},
			want: []uuid.UUID{b},
		},
		{
			name: "nothing given",
			meta: LbzTrackMeta{},
			want: []uuid.UUID{},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ArtistMbzIDsFromTrackMeta(tc.meta)
			if len(got) != len(tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("got %v, want %v", got, tc.want)
				}
			}
		})
	}
}
