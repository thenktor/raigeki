package handlers

import (
	"encoding/json"
	"math"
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

// Some exporters write whole numbers as floats (1796331386.0), which plain
// integer fields reject. Listens from those exports used to be skipped with
// "cannot unmarshal number ... into Go struct field ... of type int64".
func TestLbzPayloadAcceptsFloatNumbers(t *testing.T) {
	tests := []struct {
		name        string
		body        string
		wantAt      int64
		wantSeconds int32
	}{
		{
			name:        "integers",
			body:        `{"payload":[{"listened_at":1796331386,"track_metadata":{"artist_name":"a","track_name":"t","additional_info":{"duration_ms":197270}}}]}`,
			wantAt:      1796331386,
			wantSeconds: 197,
		},
		{
			name:        "floats with .0",
			body:        `{"payload":[{"listened_at":1796331386.0,"track_metadata":{"artist_name":"a","track_name":"t","additional_info":{"duration_ms":197270.0}}}]}`,
			wantAt:      1796331386,
			wantSeconds: 197,
		},
		{
			name:        "floats with fraction",
			body:        `{"payload":[{"listened_at":1796331386.789,"track_metadata":{"artist_name":"a","track_name":"t","additional_info":{"duration":197.9}}}]}`,
			wantAt:      1796331386,
			wantSeconds: 197,
		},
		{
			name:        "numeric strings",
			body:        `{"payload":[{"listened_at":"1796331386","track_metadata":{"artist_name":"a","track_name":"t","additional_info":{"duration_ms":"197270"}}}]}`,
			wantAt:      1796331386,
			wantSeconds: 197,
		},
		{
			name:        "missing values",
			body:        `{"payload":[{"track_metadata":{"artist_name":"a","track_name":"t"}}]}`,
			wantAt:      0,
			wantSeconds: 0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var req LbzSubmitListenRequest
			if err := json.Unmarshal([]byte(tc.body), &req); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if len(req.Payload) != 1 {
				t.Fatalf("payload has %d listens, want 1", len(req.Payload))
			}
			listen := req.Payload[0]
			if got := int64(listen.ListenedAt); got != tc.wantAt {
				t.Errorf("listened_at = %d, want %d", got, tc.wantAt)
			}
			if got := DurationSeconds(listen.TrackMeta.AdditionalInfo); got != tc.wantSeconds {
				t.Errorf("duration = %d, want %d", got, tc.wantSeconds)
			}
		})
	}
}

func TestDurationSecondsClamps(t *testing.T) {
	if got := DurationSeconds(LbzAdditionalInfo{DurationMs: LbzNumber(1e15)}); got != math.MaxInt32 {
		t.Errorf("got %d, want %d", got, math.MaxInt32)
	}
	if got := DurationSeconds(LbzAdditionalInfo{Duration: LbzNumber(-5)}); got != 0 {
		t.Errorf("got %d, want 0", got)
	}
}

func TestTrackTitleAliasesFromTrackMeta(t *testing.T) {
	tests := []struct {
		name string
		meta LbzTrackMeta
		want []string
	}{
		{"canonical title from mbid_mapping", LbzTrackMeta{TrackName: "tokyo calling", MBIDMapping: LbzMBIDMapping{RecordingName: "Tokyo Calling"}}, []string{"Tokyo Calling"}},
		{"identical title", LbzTrackMeta{TrackName: "Tokyo Calling", MBIDMapping: LbzMBIDMapping{RecordingName: "Tokyo Calling"}}, nil},
		{"no recording name", LbzTrackMeta{TrackName: "Tokyo Calling"}, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := TrackTitleAliasesFromTrackMeta(tc.meta)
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
