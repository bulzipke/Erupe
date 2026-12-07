CREATE TABLE IF NOT EXISTS public.monthly_course_gift_claims (
    user_id integer NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
    course_id smallint NOT NULL CHECK (course_id IN (27, 28)),
    period_start timestamptz NOT NULL,
    PRIMARY KEY (user_id, course_id)
);
