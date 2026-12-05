-- One prize grants Hunter Medal Red x1 and Hunter Medal White x2.
BEGIN;

DO $catalog$
DECLARE
    shop CONSTANT integer := 65;
    medal_entries integer[];
    prize integer;
BEGIN
    PERFORM id FROM public.gacha_shop
    WHERE id = shop AND name = '특전 뽑기' AND gacha_type = 0
    FOR UPDATE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'Expected normal special gacha at shop %', shop;
    END IF;

    SELECT array_agg(DISTINCT e.id) INTO medal_entries
    FROM public.gacha_entries e JOIN public.gacha_items i ON i.entry_id = e.id
    WHERE e.gacha_id = shop AND i.item_type = 7 AND i.item_id IN (9661, 9663);

    IF EXISTS (
        SELECT 1 FROM public.gacha_entries
        WHERE id = ANY(medal_entries)
          AND ROW(entry_type, rarity, item_type, item_number, item_quantity, rolls, frontier_points, daily_limit)
              IS DISTINCT FROM ROW(100, 0, 0, 0, 0, 0, 0, 0)
    ) THEN
        RAISE EXCEPTION 'Unexpected special gacha medal entry settings';
    END IF;

    IF cardinality(medal_entries) = 1 THEN
        prize := medal_entries[1];
        IF EXISTS (SELECT 1 FROM public.gacha_entries WHERE id = prize AND weight = 16)
           AND (SELECT array_agg(ARRAY[item_type, item_id, quantity] ORDER BY item_id)
                FROM public.gacha_items WHERE entry_id = prize)
               = ARRAY[[7, 9661, 1], [7, 9663, 2]] THEN
            RETURN;
        END IF;
        RAISE EXCEPTION 'Existing special gacha medal bundle does not match the catalog';
    END IF;

    IF medal_entries IS NOT NULL THEN
        IF cardinality(medal_entries) <> 2
           OR (SELECT count(*) FROM public.gacha_entries e JOIN public.gacha_items i ON i.entry_id = e.id
               WHERE e.id = ANY(medal_entries) AND e.weight = 19
                 AND i.item_type = 7 AND i.item_id IN (9661, 9663) AND i.quantity = 2) <> 2
           OR (SELECT array_agg(item_id ORDER BY item_id) FROM public.gacha_items
               WHERE entry_id = ANY(medal_entries)) IS DISTINCT FROM ARRAY[9661, 9663] THEN
            RAISE EXCEPTION 'Existing special gacha medal prizes differ from the previous catalog';
        END IF;

        -- Detach the old entries from the shop while retaining their item lookup
        -- for a draw that selected an entry just before this transaction committed.
        UPDATE public.gacha_entries SET gacha_id = NULL WHERE id = ANY(medal_entries);
    END IF;

    INSERT INTO public.gacha_entries
        (gacha_id, entry_type, item_type, item_number, item_quantity,
         weight, rarity, rolls, frontier_points, daily_limit)
    VALUES (shop, 100, 0, 0, 0, 16, 0, 0, 0, 0)
    RETURNING id INTO prize;

    INSERT INTO public.gacha_items (entry_id, item_type, item_id, quantity)
    VALUES (prize, 7, 9661, 1), (prize, 7, 9663, 2);
END;
$catalog$;

COMMIT;
