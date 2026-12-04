-- Add one equipment prize to this server's existing ZZ special gacha.
BEGIN;

DO $catalog$
DECLARE
    shop CONSTANT integer := 65;
    bundle_name CONSTANT text := 'HL리워드 묶음';
    previous_bundle_name CONSTANT text := 'HL리워드';
    items CONSTANT integer[] := ARRAY[13626,13627,13792,14007,14408,14415,15207,15208,16452,16453];
    quantities CONSTANT integer[] := ARRAY[1,1,5,5,5,5,5,5,5,5];
    bundle integer;
    prize_weight integer;
    distinct_weights integer;
BEGIN
    PERFORM id FROM gacha_shop WHERE id=shop AND name='특전 뽑기' AND gacha_type=0 FOR UPDATE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'Expected normal special gacha at shop %', shop;
    END IF;

    SELECT id INTO bundle FROM gacha_entries
    WHERE gacha_id=shop AND entry_type=100 AND name IN (bundle_name, previous_bundle_name);
    IF FOUND THEN
        IF (SELECT count(*) FROM gacha_entries WHERE gacha_id=shop AND entry_type=100
                AND name IN (bundle_name, previous_bundle_name)) <> 1
           OR NOT EXISTS (SELECT 1 FROM gacha_entries WHERE id=bundle AND rarity=0
                           AND item_type=0 AND item_number=0 AND item_quantity=0)
           OR (SELECT array_agg(item_id::integer ORDER BY id) FROM gacha_items WHERE entry_id=bundle) IS DISTINCT FROM items
           OR (SELECT array_agg(quantity::integer ORDER BY id) FROM gacha_items WHERE entry_id=bundle) IS DISTINCT FROM quantities
           OR EXISTS (SELECT 1 FROM gacha_items WHERE entry_id=bundle AND item_type<>7) THEN
            RAISE EXCEPTION 'Existing HL Reward prize differs from the expected bundle';
        END IF;
        UPDATE gacha_entries SET name=bundle_name WHERE id=bundle AND name=previous_bundle_name;
        RETURN;
    END IF;

    SELECT min(e.weight), count(DISTINCT e.weight) INTO prize_weight, distinct_weights
    FROM gacha_entries e WHERE e.gacha_id=shop AND e.entry_type=100
      AND EXISTS (SELECT 1 FROM gacha_items i WHERE i.entry_id=e.id);
    IF distinct_weights <> 1 OR prize_weight <= 0 THEN
        RAISE EXCEPTION 'Expected a single positive prize weight in special gacha %', shop;
    END IF;

    INSERT INTO gacha_entries
        (gacha_id, entry_type, item_type, item_number, item_quantity, weight, rarity,
         rolls, frontier_points, daily_limit, name)
    VALUES (shop,100,0,0,0,prize_weight,0,0,0,0,bundle_name)
    RETURNING id INTO bundle;

    -- Weapon tickets are single crafts. Armor and appearance tickets cover
    -- five pieces per set. The first five rows identify the client preview.
    INSERT INTO gacha_items (entry_id,item_type,item_id,quantity)
    SELECT bundle,7,item_id,quantity
    FROM unnest(items,quantities) WITH ORDINALITY AS item(item_id,quantity,position)
    ORDER BY position;
END;
$catalog$;

COMMIT;
