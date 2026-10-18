-- Link historical finalized per-environment matches into explicit aggregate
-- membership. Preserve the original red-derived Loki tenant for the first
-- pairing wherever possible; later pairings receive a separate tenant.
CREATE EXTENSION IF NOT EXISTS pgcrypto;

DO $$
DECLARE
    item record;
    conflicting record;
    target_id text;
    red_id text;
    pair_id text;
    current_blue text;
    red_used boolean;
BEGIN
    SELECT a.campaign_id, red.team_id AS red_team_id INTO conflicting
    FROM assignments a
    JOIN campaigns c ON c.id = a.campaign_id AND c.mode = 'offensive'
    JOIN matches m ON m.assignment_id = a.id AND m.finalized
    JOIN match_seats red ON red.match_id = m.id AND red.role = 'red'
    LEFT JOIN match_seats blue ON blue.match_id = m.id AND blue.role = 'blue'
    GROUP BY a.campaign_id, red.team_id
    HAVING count(DISTINCT COALESCE(blue.team_id, '<none>')) > 1
    LIMIT 1;
    IF FOUND THEN
        RAISE EXCEPTION 'conflicting offensive blue seats for campaign % red team %',
            conflicting.campaign_id, conflicting.red_team_id;
    END IF;

    FOR item IN
        SELECT a.id AS assignment_id, a.campaign_id, red.team_id AS red_team_id,
               blue.team_id AS blue_team_id, a.revision_id, cs.ordinal,
               c.max_active_per_team
        FROM assignments a
        JOIN matches m ON m.assignment_id = a.id AND m.finalized
        JOIN match_seats red ON red.match_id = m.id AND red.role = 'red'
        LEFT JOIN match_seats blue ON blue.match_id = m.id AND blue.role = 'blue'
        JOIN campaigns c ON c.id = a.campaign_id
        JOIN campaign_scenarios cs ON cs.campaign_id = a.campaign_id AND cs.revision_id = a.revision_id
        WHERE NOT EXISTS (SELECT 1 FROM match_group_environments e WHERE e.assignment_id = a.id)
        ORDER BY a.campaign_id, red.team_id, blue.team_id NULLS FIRST, cs.ordinal, a.id
    LOOP
        SELECT g.id INTO target_id
        FROM match_groups g
        WHERE g.campaign_id = item.campaign_id
          AND g.red_team_id = item.red_team_id
          AND g.blue_team_id IS NOT DISTINCT FROM item.blue_team_id;

        IF target_id IS NULL THEN
            red_id := 'match-group-' || substring(encode(digest(
                convert_to(item.campaign_id, 'UTF8') || decode('00','hex') ||
                convert_to('match-group', 'UTF8') || decode('00','hex') ||
                convert_to(item.red_team_id, 'UTF8'), 'sha256'), 'hex'), 1, 16);
            SELECT COALESCE(g.blue_team_id, ''), EXISTS (
                SELECT 1 FROM match_group_environments e WHERE e.match_group_id = g.id
            ) INTO current_blue, red_used
            FROM match_groups g WHERE g.id = red_id FOR UPDATE;

            IF NOT FOUND THEN
                target_id := red_id;
                INSERT INTO match_groups (id,campaign_id,red_team_id,blue_team_id,max_active_environments)
                VALUES (target_id,item.campaign_id,item.red_team_id,item.blue_team_id,item.max_active_per_team);
            ELSIF NOT red_used AND current_blue = '' THEN
                target_id := red_id;
                UPDATE match_groups SET blue_team_id = item.blue_team_id WHERE id = target_id;
            ELSE
                pair_id := 'match-group-' || substring(encode(digest(
                    convert_to(item.campaign_id, 'UTF8') || decode('00','hex') ||
                    convert_to('match-pair', 'UTF8') || decode('00','hex') ||
                    convert_to(item.red_team_id, 'UTF8') || decode('00','hex') ||
                    convert_to(COALESCE(item.blue_team_id, '<none>'), 'UTF8'), 'sha256'), 'hex'), 1, 16);
                target_id := pair_id;
                INSERT INTO match_groups (id,campaign_id,red_team_id,blue_team_id,max_active_environments)
                VALUES (target_id,item.campaign_id,item.red_team_id,item.blue_team_id,item.max_active_per_team);
            END IF;
        END IF;

        INSERT INTO match_group_environments
            (match_group_id,campaign_id,assignment_id,scenario_revision_id,ordinal)
        VALUES (target_id,item.campaign_id,item.assignment_id,item.revision_id,item.ordinal);
        target_id := NULL;
    END LOOP;
END $$;
