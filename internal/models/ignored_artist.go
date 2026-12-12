package models

// IgnoredArtist is an artist whose scrobbles the server drops: the name a client
// sends is compared with Name, case-insensitively and otherwise exactly, before
// anything is stored. Note is for the reader who later wonders why.
type IgnoredArtist struct {
	ID        int32  `json:"id"`
	Name      string `json:"name"`
	Note      string `json:"note"`
	CreatedAt int64  `json:"created_at"`
}
