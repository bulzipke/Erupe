-- Update the shared lookup for booth previews and new weekly settlements.
CREATE OR REPLACE FUNCTION mezfes_weekly_reward(game_stage smallint, game_place bigint)
RETURNS integer LANGUAGE sql IMMUTABLE AS $$
    SELECT CASE WHEN game_stage IN (463,465) THEN
        CASE game_place WHEN 1 THEN 50000 WHEN 2 THEN 30000 WHEN 3 THEN 20000 ELSE 10000 END
    ELSE
        CASE game_place WHEN 1 THEN 10000 WHEN 2 THEN 7000 WHEN 3 THEN 5000 ELSE 3000 END
    END
$$;
