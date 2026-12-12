-- A song's radio version ("Night Ferry (Radio Version)") or a title with the word ("Radio
-- Lullaby") is no radio show, but the importer filed spoken whatever a file's own name said radio
-- (or ラジオ) of. It now goes by folders and album tags for that, a file's name being its title; the
-- songs it filed so go back to music: spoken by no change of the user's, imported from files whose
-- name says radio and of which nothing else could have said spoken (LIKE, wider than the rules:
-- spoken is kept when in doubt, and when what a file was imported from is not known).
UPDATE tracks SET kind = 'music'
WHERE kind = 'spoken'
    AND NOT EXISTS (SELECT 1 FROM edits e WHERE e.target = 'track' AND e.target_id = tracks.id AND e.field = 'kind')
    AND EXISTS (SELECT 1 FROM import_items i WHERE i.track_id = tracks.id AND i.state = 'published')
    AND NOT EXISTS (
        SELECT 1 FROM (
            SELECT coalesce(json_valid(info), 0) AS known,
                CASE WHEN json_valid(info) THEN lower(coalesce(json_extract(info, '$.tags.genre'), '')) ELSE '' END AS genre,
                CASE WHEN json_valid(info) THEN lower(coalesce(json_extract(info, '$.tags.album'), '')) ELSE '' END AS album,
                lower(rtrim(rel_path, replace(rel_path, '/', ''))) AS dir,
                lower(substr(rel_path, length(rtrim(rel_path, replace(rel_path, '/', ''))) + 1)) AS file
            FROM import_items WHERE track_id = tracks.id AND state = 'published')
        WHERE NOT known
            OR genre IN ('spoken', 'spoken word', 'drama', 'radio', 'audio drama', 'audiodrama', 'audiobook')
            OR genre LIKE '%朗読%' OR genre LIKE '%ドラマ%'
            OR album LIKE '%drama%' OR album LIKE '%radio%' OR album LIKE '%djcd%' OR album LIKE '%ドラマ%' OR album LIKE '%ラジオ%'
            OR dir LIKE '%drama%' OR dir LIKE '%radio%' OR dir LIKE '%djcd%' OR dir LIKE '%ドラマ%' OR dir LIKE '%ラジオ%'
            OR file LIKE '%drama%' OR file LIKE '%djcd%' OR file LIKE '%ドラマ%'
            OR (file NOT LIKE '%radio%' AND file NOT LIKE '%ラジオ%'));
