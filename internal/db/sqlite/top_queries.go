package sqlite

import "fmt"

// The paginated top queries (GetTopArtists/Albums/TracksPaginated) come in two
// paths. Per period they aggregate the listens, grouped per track first — the
// covering index idx_listens_listened_at_track_id serves that without touching
// the table — so the joins run once per track group instead of once per listen
// row. At all time they aggregate the per-track listen counter and never scan
// the listens table at all. The scaffolding below is shared, so a fix lands in
// one place; each caller supplies only its aggregate, its key and its final
// SELECT. The helpers return query fragments only — the bind args stay with the
// caller, in the order the fragments introduce their placeholders.

// trackListensCTE groups the listens of a time range per track. Placeholders: t1, t2.
const trackListensCTE = `
	WITH TrackListens AS (
		SELECT track_id, COUNT(*) AS listen_count
		FROM listens
		WHERE listened_at BETWEEN ? AND ?
		GROUP BY track_id
	)`

// periodAggCTE aggregates TrackListens per item: keyExpr is selected and grouped
// by, tail carries the variant's extra joins and optional WHERE filter (its
// placeholders bind after t1, t2). tail starts with a space (" JOIN …",
// " WHERE …") — it is appended directly after the tracks join. Appended after
// trackListensCTE.
func periodAggCTE(name, keyExpr, tail string) string {
	return fmt.Sprintf(`,
		%s AS (
			SELECT %s,
			       SUM(tl.listen_count) AS listen_count,
			       COALESCE(SUM(tl.listen_count * t.duration), 0) AS time_listened
			FROM TrackListens tl
			JOIN tracks t ON t.id = tl.track_id%s
			GROUP BY %s
		)`, name, keyExpr, tail, keyExpr)
}

// rankedPeriodCTE ranks and pages an aggregate CTE. Placeholders: limit, offset.
// Appended after periodAggCTE.
func rankedPeriodCTE(aggName, rankedName, key string) string {
	return fmt.Sprintf(`,
		%s AS (
			SELECT %s, listen_count, time_listened,
			       RANK() OVER (ORDER BY listen_count DESC) AS rank,
			       COUNT(*) OVER () AS total_count
			FROM %s
			ORDER BY listen_count DESC, %s
			LIMIT ? OFFSET ?
		)`, rankedName, key, aggName, key)
}

// counterGroupedCTE ranks tracks.listen_count aggregated over a joined source
// (artists via artist_tracks, albums via artist_releases). Placeholders: the
// WHERE's own args, then limit, offset. Replaces the whole WITH clause.
func counterGroupedCTE(rankedName, from, where, keyExpr, keyAlias string) string {
	w := ""
	if where != "" {
		w = " WHERE " + where
	}
	return fmt.Sprintf(`WITH %s AS (
		SELECT %s AS %s,
		       SUM(t.listen_count) AS listen_count,
		       COALESCE(SUM(t.listen_count * t.duration), 0) AS time_listened,
		       RANK() OVER (ORDER BY SUM(t.listen_count) DESC) AS rank,
		       COUNT(*) OVER () AS total_count
		FROM %s%s
		GROUP BY %s
		ORDER BY listen_count DESC, %s
		LIMIT ? OFFSET ?
	)`, rankedName, keyExpr, keyAlias, from, w, keyExpr, keyAlias)
}

// counterFlatCTE ranks tracks directly (one row per track, no GROUP BY).
// Placeholders: the WHERE's own args, then limit, offset. Replaces the whole
// WITH clause.
func counterFlatCTE(rankedName, from, where, key, keyAlias string) string {
	w := ""
	if where != "" {
		w = " WHERE " + where
	}
	return fmt.Sprintf(`WITH %s AS (
		SELECT %s AS %s,
		       t.listen_count,
		       t.listen_count * t.duration AS time_listened,
		       RANK() OVER (ORDER BY t.listen_count DESC) AS rank,
		       COUNT(*) OVER () AS total_count
		FROM %s%s
		ORDER BY t.listen_count DESC, %s
		LIMIT ? OFFSET ?
	)`, rankedName, key, keyAlias, from, w, key)
}
