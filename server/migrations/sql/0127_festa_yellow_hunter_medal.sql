-- The 100th Japanese Hunters' Festival awarded one medal per 100 personal
-- souls, up to 100 medals. Use six existing milestones on the 2,000-soul
-- personal score track. The first column contains the original stored goals;
-- the current score cutoffs are 100, 200, 500, 1,000, 1,500 and 2,000.
-- https://web.archive.org/web/20160805061053/http://cog-members.mhf-g.jp:80/sp/news/11370.html
-- https://web.archive.org/web/20160805061053/http://cog-members.mhf-g.jp:80/sp/news/11370.html
LOCK TABLE public.festa_prizes IN SHARE ROW EXCLUSIVE MODE;

INSERT INTO public.festa_prizes (type, tier, souls_req, item_id, num_item)
SELECT 'personal', bracket.tier, goal.souls_req, 9666, goal.medals
FROM generate_series(1, 3) AS bracket(tier)
CROSS JOIN (VALUES (200, 1), (400, 1), (1000, 3), (2500, 5), (7000, 5), (30000, 5))
    AS goal(souls_req, medals)
WHERE NOT EXISTS (
    SELECT 1 FROM public.festa_prizes p
    WHERE p.type = 'personal' AND p.tier = bracket.tier AND p.souls_req = goal.souls_req
      AND p.item_id = 9666
)
ORDER BY bracket.tier, goal.souls_req;
