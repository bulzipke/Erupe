-- Run after editing the special gacha prizes. Match the weight tiers in
-- docs/special-gacha.md using distinct item types and IDs within each prize.
BEGIN;

DO $weights$
DECLARE
    shop CONSTANT integer := 65;
BEGIN
    PERFORM id FROM gacha_shop WHERE id = shop AND name = '특전 뽑기' AND gacha_type = 0 FOR UPDATE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'Expected normal special gacha at shop %', shop;
    END IF;

    WITH item_counts AS (
        SELECT e.id, count(DISTINCT (i.item_type, i.item_id)) AS item_count
        FROM gacha_entries e
        JOIN gacha_items i ON i.entry_id = e.id
        WHERE e.gacha_id = shop AND e.entry_type = 100 AND e.weight > 0
        GROUP BY e.id
    ), prize_weights AS (
        SELECT id, CASE item_count WHEN 1 THEN 19 WHEN 2 THEN 16 WHEN 3 THEN 12 ELSE 10 END AS weight
        FROM item_counts
    )
    UPDATE gacha_entries e SET weight = p.weight
    FROM prize_weights p
    WHERE e.id = p.id AND e.weight <> p.weight;
END;
$weights$;

COMMIT;
