-- One accepted overflow increment belongs to one character's admitted run.
-- The inventory save and this receipt commit in the same transaction.
CREATE TABLE IF NOT EXISTS public.character_quest_clear_receipts (
    character_id integer NOT NULL REFERENCES public.characters(id) ON DELETE CASCADE,
    reset_token bigint NOT NULL,
    quest_id integer NOT NULL CHECK (quest_id BETWEEN 1 AND 65535),
    admitted_at timestamptz NOT NULL,
    completion_count integer NOT NULL CHECK (completion_count BETWEEN 1 AND 65535),
    PRIMARY KEY (character_id, reset_token, quest_id, admitted_at)
);
