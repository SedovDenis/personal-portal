-- Calendar v1: no existing Personal Portal tables or records are changed.
-- Run after a database backup and with SET ROLE portal_user.
BEGIN;

CREATE TABLE IF NOT EXISTS public.calendar_preferences (
    user_id BIGINT PRIMARY KEY REFERENCES public.portal_users(id) ON DELETE CASCADE,
    timezone TEXT NOT NULL DEFAULT 'Europe/Moscow',
    week_starts_on SMALLINT NOT NULL DEFAULT 1 CHECK (week_starts_on IN (0, 1)),
    notify_telegram BOOLEAN NOT NULL DEFAULT FALSE,
    notify_browser BOOLEAN NOT NULL DEFAULT FALSE,
    notify_portal BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS public.calendar_events (
    id BIGSERIAL PRIMARY KEY,
    owner_id BIGINT NOT NULL REFERENCES public.portal_users(id) ON DELETE RESTRICT,
    title TEXT NOT NULL CHECK (char_length(btrim(title)) BETWEEN 1 AND 180),
    description TEXT NOT NULL DEFAULT '',
    starts_on DATE NOT NULL,
    ends_on DATE NOT NULL,
    starts_at TIME WITHOUT TIME ZONE,
    ends_at TIME WITHOUT TIME ZONE,
    is_all_day BOOLEAN NOT NULL DEFAULT FALSE,
    timezone TEXT NOT NULL DEFAULT 'Europe/Moscow',
    color TEXT NOT NULL DEFAULT 'violet' CHECK (color IN ('violet','blue','green','amber','rose')),
    reminder_minutes INTEGER CHECK (reminder_minutes IN (0,5,15,60,1440)),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT calendar_dates_valid CHECK (
        ends_on >= starts_on
        AND (
            (is_all_day AND starts_at IS NULL AND ends_at IS NULL)
            OR (NOT is_all_day AND starts_at IS NOT NULL AND ends_at IS NOT NULL
                AND (ends_on > starts_on OR ends_at > starts_at))
        )
    )
);

CREATE INDEX IF NOT EXISTS calendar_events_owner_range_idx
    ON public.calendar_events (owner_id, starts_on, ends_on);
CREATE INDEX IF NOT EXISTS calendar_events_range_idx
    ON public.calendar_events (starts_on, ends_on);

CREATE TABLE IF NOT EXISTS public.calendar_event_shares (
    event_id BIGINT NOT NULL REFERENCES public.calendar_events(id) ON DELETE CASCADE,
    user_id BIGINT NOT NULL REFERENCES public.portal_users(id) ON DELETE CASCADE,
    PRIMARY KEY (event_id, user_id)
);
CREATE INDEX IF NOT EXISTS calendar_event_shares_user_idx
    ON public.calendar_event_shares (user_id, event_id);

COMMIT;
