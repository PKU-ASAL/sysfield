--
-- PostgreSQL database dump
--



SET statement_timeout = 0;
SET lock_timeout = 0;
SET idle_in_transaction_session_timeout = 0;
SET client_encoding = 'UTF8';
SET standard_conforming_strings = on;
SELECT pg_catalog.set_config('search_path', '', false);
SET check_function_bodies = false;
SET xmloption = content;
SET client_min_messages = warning;
SET row_security = off;

SET default_tablespace = '';

SET default_table_access_method = heap;

--
-- Name: access_leases; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.access_leases (
    assignment_id text NOT NULL,
    peer_id text NOT NULL,
    granted_at timestamp with time zone NOT NULL,
    revoked_at timestamp with time zone,
    expires_at timestamp with time zone NOT NULL,
    deregistered_at timestamp with time zone
);


--
-- Name: admin_invites; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.admin_invites (
    issuer text NOT NULL,
    student_id text NOT NULL,
    invited_by_user_id uuid NOT NULL,
    accepted_by_user_id uuid,
    status text DEFAULT 'pending'::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    accepted_at timestamp with time zone,
    revoked_at timestamp with time zone,
    CONSTRAINT admin_invites_status_check CHECK ((status = ANY (ARRAY['pending'::text, 'accepted'::text, 'revoked'::text])))
);


--
-- Name: api_credentials; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.api_credentials (
    id text NOT NULL,
    name text NOT NULL,
    token_hash text NOT NULL,
    subject_kind text NOT NULL,
    subject_user_id uuid,
    subject_external_id text,
    issuer_kind text NOT NULL,
    issuer_user_id uuid,
    issuer_external_id text,
    scopes text[] NOT NULL,
    campaign_id text DEFAULT ''::text NOT NULL,
    team_id text DEFAULT ''::text NOT NULL,
    assignment_id text DEFAULT ''::text NOT NULL,
    generation integer DEFAULT 0 NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    revoked_at timestamp with time zone,
    CONSTRAINT api_credentials_check CHECK ((expires_at > created_at)),
    CONSTRAINT api_credentials_check1 CHECK ((((subject_kind = 'user'::text) AND (subject_user_id IS NOT NULL) AND (subject_external_id IS NULL)) OR ((subject_kind <> 'user'::text) AND (subject_user_id IS NULL) AND (subject_external_id IS NOT NULL)))),
    CONSTRAINT api_credentials_check2 CHECK ((((issuer_kind = 'user'::text) AND (issuer_user_id IS NOT NULL) AND (issuer_external_id IS NULL)) OR ((issuer_kind <> 'user'::text) AND (issuer_user_id IS NULL) AND (issuer_external_id IS NOT NULL)))),
    CONSTRAINT api_credentials_scopes_check CHECK ((cardinality(scopes) > 0)),
    CONSTRAINT api_credentials_subject_kind_check CHECK ((subject_kind = ANY (ARRAY['user'::text, 'team'::text, 'service'::text])))
);


--
-- Name: assignment_cleanup; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.assignment_cleanup (
    assignment_id text NOT NULL,
    state text DEFAULT 'pending'::text NOT NULL,
    completed_at timestamp with time zone,
    CONSTRAINT assignment_cleanup_state_check CHECK ((state = ANY (ARRAY['pending'::text, 'complete'::text])))
);


--
-- Name: assignment_events; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.assignment_events (
    id bigint NOT NULL,
    assignment_id text NOT NULL,
    occurred_at timestamp with time zone NOT NULL,
    actor text NOT NULL,
    from_phase text NOT NULL,
    to_phase text NOT NULL,
    reason text NOT NULL,
    message text DEFAULT ''::text NOT NULL,
    observed boolean NOT NULL,
    conditions jsonb,
    CONSTRAINT assignment_events_check CHECK (((to_phase <> 'failed'::text) OR (conditions IS NOT NULL)))
);


--
-- Name: assignment_events_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.assignment_events_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: assignment_events_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.assignment_events_id_seq OWNED BY public.assignment_events.id;


--
-- Name: assignment_subnets; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.assignment_subnets (
    assignment_id text NOT NULL,
    generation integer NOT NULL,
    subnet_index integer NOT NULL,
    allocated_at timestamp with time zone DEFAULT now() NOT NULL,
    released_at timestamp with time zone,
    CONSTRAINT assignment_subnets_generation_check CHECK ((generation >= 0)),
    CONSTRAINT assignment_subnets_subnet_index_check CHECK (((subnet_index >= 0) AND (subnet_index < 1024)))
);


--
-- Name: assignments; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.assignments (
    id text NOT NULL,
    campaign_id text NOT NULL,
    team_id text NOT NULL,
    revision_id text NOT NULL,
    topology_name text NOT NULL,
    inputs_digest text NOT NULL,
    ready_deadline_at timestamp with time zone NOT NULL,
    outcome text,
    failure_class text,
    failure_message text,
    generation integer DEFAULT 0 NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    sysbox_revision text DEFAULT ''::text NOT NULL,
    canary_variable text DEFAULT ''::text NOT NULL,
    active boolean DEFAULT true NOT NULL,
    CONSTRAINT assignments_outcome_check CHECK (((outcome IS NULL) OR (outcome = ANY (ARRAY['ready'::text, 'failed'::text, 'destroyed'::text]))))
);


--
-- Name: browser_sessions; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.browser_sessions (
    token_hash text NOT NULL,
    user_id uuid NOT NULL,
    auth_mode text NOT NULL,
    campaign_id text DEFAULT ''::text NOT NULL,
    team_id text DEFAULT ''::text NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    join_attempts integer DEFAULT 0 NOT NULL,
    join_window timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT browser_sessions_auth_mode_check CHECK ((auth_mode = ANY (ARRAY['oidc'::text, 'local'::text])))
);


--
-- Name: campaign_announcements; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.campaign_announcements (
    id bigint NOT NULL,
    campaign_id text NOT NULL,
    title text NOT NULL,
    content text NOT NULL,
    author_user_id uuid NOT NULL,
    published_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    pinned boolean DEFAULT false NOT NULL,
    archived_at timestamp with time zone,
    CONSTRAINT campaign_announcements_content_check CHECK (((length(content) >= 1) AND (length(content) <= 20000))),
    CONSTRAINT campaign_announcements_title_check CHECK (((length(title) >= 1) AND (length(title) <= 200)))
);


--
-- Name: campaign_announcements_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.campaign_announcements_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: campaign_announcements_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.campaign_announcements_id_seq OWNED BY public.campaign_announcements.id;


--
-- Name: campaign_scenarios; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.campaign_scenarios (
    campaign_id text NOT NULL,
    revision_id text NOT NULL,
    display_name text NOT NULL,
    ordinal integer NOT NULL
);


--
-- Name: campaign_teams; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.campaign_teams (
    campaign_id text NOT NULL,
    team_id text NOT NULL,
    name text NOT NULL,
    invited_student_id text,
    invited_issuer text,
    member_user_id uuid,
    CONSTRAINT campaign_teams_invitation_pair CHECK (((invited_issuer IS NULL) = (invited_student_id IS NULL)))
);


--
-- Name: campaigns; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.campaigns (
    id text NOT NULL,
    name text NOT NULL,
    state text NOT NULL,
    window_open_at timestamp with time zone NOT NULL,
    window_close_at timestamp with time zone NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    disclosure text DEFAULT 'low'::text NOT NULL,
    max_teams integer DEFAULT 0 NOT NULL,
    max_active_per_team integer DEFAULT 1 NOT NULL,
    access_code_hash text,
    access_code_encrypted text,
    CONSTRAINT campaigns_max_active_per_team_check CHECK ((max_active_per_team >= 1)),
    CONSTRAINT campaigns_state_check CHECK ((state = ANY (ARRAY['draft'::text, 'committed'::text, 'open'::text, 'closed'::text, 'archived'::text, 'discarded'::text])))
);


--
-- Name: canaries; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.canaries (
    assignment_id text NOT NULL,
    key text NOT NULL,
    digest text NOT NULL
);


--
-- Name: local_admin_credentials; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.local_admin_credentials (
    id smallint DEFAULT 1 NOT NULL,
    user_id uuid NOT NULL,
    username text NOT NULL,
    password_hash text NOT NULL,
    CONSTRAINT local_admin_credentials_id_check CHECK ((id = 1))
);


--
-- Name: oauth_login_flows; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.oauth_login_flows (
    state_hash text NOT NULL,
    browser_hash text NOT NULL,
    verifier text NOT NULL,
    nonce text NOT NULL,
    return_to text NOT NULL,
    expires_at timestamp with time zone NOT NULL
);


--
-- Name: observations; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.observations (
    id bigint NOT NULL,
    assignment_id text NOT NULL,
    source text NOT NULL,
    external_ref text NOT NULL,
    occurred_at timestamp with time zone NOT NULL,
    metadata jsonb DEFAULT '{}'::jsonb NOT NULL
);


--
-- Name: observations_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.observations_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: observations_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.observations_id_seq OWNED BY public.observations.id;


--
-- Name: oidc_identities; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.oidc_identities (
    issuer text NOT NULL,
    subject text NOT NULL,
    user_id uuid NOT NULL,
    student_id text NOT NULL,
    profile jsonb DEFAULT '{}'::jsonb NOT NULL
);


--
-- Name: provisioned_packages; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.provisioned_packages (
    assignment_id text NOT NULL,
    assignment_version bigint NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    encrypted_payload bytea NOT NULL
);


--
-- Name: scenarios; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.scenarios (
    revision_id text NOT NULL,
    digest text NOT NULL,
    bundle_ref text NOT NULL,
    published_at timestamp with time zone NOT NULL,
    metadata jsonb DEFAULT '{}'::jsonb NOT NULL,
    canary_variable text DEFAULT ''::text NOT NULL
);


--
-- Name: score_awards; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.score_awards (
    event_id bigint NOT NULL,
    campaign_id text NOT NULL,
    assignment_id text NOT NULL,
    team_id text NOT NULL,
    scoring_key text NOT NULL,
    kind text NOT NULL,
    awarded_score integer NOT NULL,
    awarded_at timestamp with time zone NOT NULL,
    metadata jsonb DEFAULT '{}'::jsonb NOT NULL,
    CONSTRAINT score_awards_awarded_score_check CHECK ((awarded_score >= 0))
);


--
-- Name: scoring_events; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.scoring_events (
    id bigint NOT NULL,
    campaign_id text NOT NULL,
    assignment_id text NOT NULL,
    scoring_key text NOT NULL,
    kind text NOT NULL,
    base_score integer NOT NULL,
    occurred_at timestamp with time zone NOT NULL,
    metadata jsonb DEFAULT '{}'::jsonb NOT NULL,
    CONSTRAINT scoring_events_base_score_check CHECK ((base_score >= 0))
);


--
-- Name: scoring_events_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.scoring_events_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: scoring_events_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.scoring_events_id_seq OWNED BY public.scoring_events.id;


--
-- Name: security_events; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.security_events (
    id bigint NOT NULL,
    occurred_at timestamp with time zone DEFAULT now() NOT NULL,
    subject_kind text NOT NULL,
    subject_user_id uuid,
    subject_external_id text,
    credential_id text NOT NULL,
    action text NOT NULL,
    CONSTRAINT security_events_check CHECK ((((subject_kind = 'user'::text) AND (subject_user_id IS NOT NULL) AND (subject_external_id IS NULL)) OR ((subject_kind <> 'user'::text) AND (subject_user_id IS NULL) AND (subject_external_id IS NOT NULL))))
);


--
-- Name: security_events_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.security_events_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: security_events_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.security_events_id_seq OWNED BY public.security_events.id;


--
-- Name: team_sessions; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.team_sessions (
    token_hash text NOT NULL,
    campaign_id text NOT NULL,
    team_id text NOT NULL,
    created_at timestamp with time zone NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    revoked_at timestamp with time zone
);


--
-- Name: team_tokens; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.team_tokens (
    id bigint NOT NULL,
    campaign_id text NOT NULL,
    team_id text NOT NULL,
    token_hash text NOT NULL,
    issued_at timestamp with time zone NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    revoked_at timestamp with time zone
);


--
-- Name: team_tokens_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.team_tokens_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: team_tokens_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.team_tokens_id_seq OWNED BY public.team_tokens.id;


--
-- Name: users; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.users (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    name text,
    email text,
    role text DEFAULT 'contestant'::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    last_login_at timestamp with time zone,
    CONSTRAINT users_role_check CHECK ((role = ANY (ARRAY['contestant'::text, 'admin'::text, 'super_admin'::text])))
);


--
-- Name: assignment_events id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.assignment_events ALTER COLUMN id SET DEFAULT nextval('public.assignment_events_id_seq'::regclass);


--
-- Name: campaign_announcements id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.campaign_announcements ALTER COLUMN id SET DEFAULT nextval('public.campaign_announcements_id_seq'::regclass);


--
-- Name: observations id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.observations ALTER COLUMN id SET DEFAULT nextval('public.observations_id_seq'::regclass);


--
-- Name: scoring_events id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.scoring_events ALTER COLUMN id SET DEFAULT nextval('public.scoring_events_id_seq'::regclass);


--
-- Name: security_events id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.security_events ALTER COLUMN id SET DEFAULT nextval('public.security_events_id_seq'::regclass);


--
-- Name: team_tokens id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.team_tokens ALTER COLUMN id SET DEFAULT nextval('public.team_tokens_id_seq'::regclass);


--
-- Name: access_leases access_leases_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.access_leases
    ADD CONSTRAINT access_leases_pkey PRIMARY KEY (assignment_id, peer_id);


--
-- Name: admin_invites admin_invites_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.admin_invites
    ADD CONSTRAINT admin_invites_pkey PRIMARY KEY (issuer, student_id);


--
-- Name: api_credentials api_credentials_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.api_credentials
    ADD CONSTRAINT api_credentials_pkey PRIMARY KEY (id);


--
-- Name: api_credentials api_credentials_token_hash_key; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.api_credentials
    ADD CONSTRAINT api_credentials_token_hash_key UNIQUE (token_hash);


--
-- Name: assignment_cleanup assignment_cleanup_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.assignment_cleanup
    ADD CONSTRAINT assignment_cleanup_pkey PRIMARY KEY (assignment_id);


--
-- Name: assignment_events assignment_events_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.assignment_events
    ADD CONSTRAINT assignment_events_pkey PRIMARY KEY (id);


--
-- Name: assignment_subnets assignment_subnets_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.assignment_subnets
    ADD CONSTRAINT assignment_subnets_pkey PRIMARY KEY (assignment_id, generation);


--
-- Name: assignments assignments_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.assignments
    ADD CONSTRAINT assignments_pkey PRIMARY KEY (id);


--
-- Name: assignments assignments_topology_name_key; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.assignments
    ADD CONSTRAINT assignments_topology_name_key UNIQUE (topology_name);


--
-- Name: browser_sessions browser_sessions_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.browser_sessions
    ADD CONSTRAINT browser_sessions_pkey PRIMARY KEY (token_hash);


--
-- Name: campaign_announcements campaign_announcements_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.campaign_announcements
    ADD CONSTRAINT campaign_announcements_pkey PRIMARY KEY (id);


--
-- Name: campaign_scenarios campaign_scenarios_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.campaign_scenarios
    ADD CONSTRAINT campaign_scenarios_pkey PRIMARY KEY (campaign_id, revision_id);


--
-- Name: campaign_teams campaign_teams_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.campaign_teams
    ADD CONSTRAINT campaign_teams_pkey PRIMARY KEY (campaign_id, team_id);


--
-- Name: campaigns campaigns_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.campaigns
    ADD CONSTRAINT campaigns_pkey PRIMARY KEY (id);


--
-- Name: canaries canaries_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.canaries
    ADD CONSTRAINT canaries_pkey PRIMARY KEY (assignment_id, key);


--
-- Name: local_admin_credentials local_admin_credentials_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.local_admin_credentials
    ADD CONSTRAINT local_admin_credentials_pkey PRIMARY KEY (id);


--
-- Name: local_admin_credentials local_admin_credentials_user_id_key; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.local_admin_credentials
    ADD CONSTRAINT local_admin_credentials_user_id_key UNIQUE (user_id);


--
-- Name: local_admin_credentials local_admin_credentials_username_key; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.local_admin_credentials
    ADD CONSTRAINT local_admin_credentials_username_key UNIQUE (username);


--
-- Name: oauth_login_flows oauth_login_flows_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.oauth_login_flows
    ADD CONSTRAINT oauth_login_flows_pkey PRIMARY KEY (state_hash);


--
-- Name: observations observations_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.observations
    ADD CONSTRAINT observations_pkey PRIMARY KEY (id);


--
-- Name: oidc_identities oidc_identities_issuer_student_id_key; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.oidc_identities
    ADD CONSTRAINT oidc_identities_issuer_student_id_key UNIQUE (issuer, student_id);


--
-- Name: oidc_identities oidc_identities_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.oidc_identities
    ADD CONSTRAINT oidc_identities_pkey PRIMARY KEY (issuer, subject);


--
-- Name: provisioned_packages provisioned_packages_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.provisioned_packages
    ADD CONSTRAINT provisioned_packages_pkey PRIMARY KEY (assignment_id);


--
-- Name: scenarios scenarios_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.scenarios
    ADD CONSTRAINT scenarios_pkey PRIMARY KEY (revision_id);


--
-- Name: score_awards score_awards_assignment_id_scoring_key_key; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.score_awards
    ADD CONSTRAINT score_awards_assignment_id_scoring_key_key UNIQUE (assignment_id, scoring_key);


--
-- Name: score_awards score_awards_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.score_awards
    ADD CONSTRAINT score_awards_pkey PRIMARY KEY (event_id);


--
-- Name: scoring_events scoring_events_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.scoring_events
    ADD CONSTRAINT scoring_events_pkey PRIMARY KEY (id);


--
-- Name: security_events security_events_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.security_events
    ADD CONSTRAINT security_events_pkey PRIMARY KEY (id);


--
-- Name: team_sessions team_sessions_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.team_sessions
    ADD CONSTRAINT team_sessions_pkey PRIMARY KEY (token_hash);


--
-- Name: team_tokens team_tokens_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.team_tokens
    ADD CONSTRAINT team_tokens_pkey PRIMARY KEY (id);


--
-- Name: team_tokens team_tokens_token_hash_key; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.team_tokens
    ADD CONSTRAINT team_tokens_token_hash_key UNIQUE (token_hash);


--
-- Name: users users_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.users
    ADD CONSTRAINT users_pkey PRIMARY KEY (id);


--
-- Name: access_leases_expiry_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX access_leases_expiry_idx ON public.access_leases USING btree (expires_at) WHERE (revoked_at IS NULL);


--
-- Name: api_credentials_subject_external; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX api_credentials_subject_external ON public.api_credentials USING btree (subject_kind, subject_external_id) WHERE (subject_external_id IS NOT NULL);


--
-- Name: api_credentials_subject_user; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX api_credentials_subject_user ON public.api_credentials USING btree (subject_user_id) WHERE (subject_user_id IS NOT NULL);


--
-- Name: assignment_events_assignment_id_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX assignment_events_assignment_id_idx ON public.assignment_events USING btree (assignment_id, occurred_at);


--
-- Name: assignment_subnets_active_slot_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE UNIQUE INDEX assignment_subnets_active_slot_idx ON public.assignment_subnets USING btree (subnet_index) WHERE (released_at IS NULL);


--
-- Name: assignments_campaign_id_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX assignments_campaign_id_idx ON public.assignments USING btree (campaign_id);


--
-- Name: browser_sessions_expiry_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX browser_sessions_expiry_idx ON public.browser_sessions USING btree (expires_at);


--
-- Name: campaign_announcements_visible_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX campaign_announcements_visible_idx ON public.campaign_announcements USING btree (campaign_id, pinned DESC, published_at DESC) WHERE (archived_at IS NULL);


--
-- Name: campaign_teams_invited_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX campaign_teams_invited_idx ON public.campaign_teams USING btree (invited_issuer, invited_student_id) WHERE (invited_student_id IS NOT NULL);

CREATE UNIQUE INDEX campaign_teams_invited_member_unique ON public.campaign_teams USING btree (campaign_id, invited_issuer, invited_student_id) WHERE (invited_student_id IS NOT NULL);


--
-- Name: campaign_teams_member_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX campaign_teams_member_idx ON public.campaign_teams USING btree (member_user_id) WHERE (member_user_id IS NOT NULL);

CREATE UNIQUE INDEX campaign_teams_user_membership_unique ON public.campaign_teams USING btree (campaign_id, member_user_id) WHERE (member_user_id IS NOT NULL);


--
-- Name: oauth_login_flows_expiry_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX oauth_login_flows_expiry_idx ON public.oauth_login_flows USING btree (expires_at);


--
-- Name: observations_assignment_id_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX observations_assignment_id_idx ON public.observations USING btree (assignment_id);


--
-- Name: score_awards_campaign_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX score_awards_campaign_idx ON public.score_awards USING btree (campaign_id, awarded_at);


--
-- Name: score_awards_team_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX score_awards_team_idx ON public.score_awards USING btree (campaign_id, team_id, awarded_at);


--
-- Name: scoring_events_key_idx; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX scoring_events_key_idx ON public.scoring_events USING btree (campaign_id, scoring_key, occurred_at, id);


--
-- Name: team_sessions_expiry; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX team_sessions_expiry ON public.team_sessions USING btree (expires_at);


--
-- Name: team_tokens_lookup; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX team_tokens_lookup ON public.team_tokens USING btree (token_hash, expires_at);


--
-- Name: access_leases access_leases_assignment_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.access_leases
    ADD CONSTRAINT access_leases_assignment_id_fkey FOREIGN KEY (assignment_id) REFERENCES public.assignments(id);


--
-- Name: admin_invites admin_invites_accepted_by_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.admin_invites
    ADD CONSTRAINT admin_invites_accepted_by_user_id_fkey FOREIGN KEY (accepted_by_user_id) REFERENCES public.users(id);


--
-- Name: admin_invites admin_invites_invited_by_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.admin_invites
    ADD CONSTRAINT admin_invites_invited_by_user_id_fkey FOREIGN KEY (invited_by_user_id) REFERENCES public.users(id);


--
-- Name: api_credentials api_credentials_issuer_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.api_credentials
    ADD CONSTRAINT api_credentials_issuer_user_id_fkey FOREIGN KEY (issuer_user_id) REFERENCES public.users(id);


--
-- Name: api_credentials api_credentials_subject_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.api_credentials
    ADD CONSTRAINT api_credentials_subject_user_id_fkey FOREIGN KEY (subject_user_id) REFERENCES public.users(id);


--
-- Name: assignment_cleanup assignment_cleanup_assignment_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.assignment_cleanup
    ADD CONSTRAINT assignment_cleanup_assignment_id_fkey FOREIGN KEY (assignment_id) REFERENCES public.assignments(id) ON DELETE CASCADE;


--
-- Name: assignment_events assignment_events_assignment_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.assignment_events
    ADD CONSTRAINT assignment_events_assignment_id_fkey FOREIGN KEY (assignment_id) REFERENCES public.assignments(id);


--
-- Name: assignment_subnets assignment_subnets_assignment_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.assignment_subnets
    ADD CONSTRAINT assignment_subnets_assignment_id_fkey FOREIGN KEY (assignment_id) REFERENCES public.assignments(id);


--
-- Name: assignments assignments_campaign_id_revision_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.assignments
    ADD CONSTRAINT assignments_campaign_id_revision_id_fkey FOREIGN KEY (campaign_id, revision_id) REFERENCES public.campaign_scenarios(campaign_id, revision_id);


--
-- Name: assignments assignments_campaign_id_team_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.assignments
    ADD CONSTRAINT assignments_campaign_id_team_id_fkey FOREIGN KEY (campaign_id, team_id) REFERENCES public.campaign_teams(campaign_id, team_id);


--
-- Name: browser_sessions browser_sessions_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.browser_sessions
    ADD CONSTRAINT browser_sessions_user_id_fkey FOREIGN KEY (user_id) REFERENCES public.users(id);


--
-- Name: campaign_announcements campaign_announcements_author_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.campaign_announcements
    ADD CONSTRAINT campaign_announcements_author_user_id_fkey FOREIGN KEY (author_user_id) REFERENCES public.users(id);


--
-- Name: campaign_announcements campaign_announcements_campaign_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.campaign_announcements
    ADD CONSTRAINT campaign_announcements_campaign_id_fkey FOREIGN KEY (campaign_id) REFERENCES public.campaigns(id) ON DELETE CASCADE;


--
-- Name: campaign_scenarios campaign_scenarios_campaign_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.campaign_scenarios
    ADD CONSTRAINT campaign_scenarios_campaign_id_fkey FOREIGN KEY (campaign_id) REFERENCES public.campaigns(id);


--
-- Name: campaign_scenarios campaign_scenarios_revision_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.campaign_scenarios
    ADD CONSTRAINT campaign_scenarios_revision_id_fkey FOREIGN KEY (revision_id) REFERENCES public.scenarios(revision_id);


--
-- Name: campaign_teams campaign_teams_campaign_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.campaign_teams
    ADD CONSTRAINT campaign_teams_campaign_id_fkey FOREIGN KEY (campaign_id) REFERENCES public.campaigns(id);


--
-- Name: campaign_teams campaign_teams_member_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.campaign_teams
    ADD CONSTRAINT campaign_teams_member_user_id_fkey FOREIGN KEY (member_user_id) REFERENCES public.users(id);


--
-- Name: canaries canaries_assignment_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.canaries
    ADD CONSTRAINT canaries_assignment_id_fkey FOREIGN KEY (assignment_id) REFERENCES public.assignments(id);


--
-- Name: local_admin_credentials local_admin_credentials_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.local_admin_credentials
    ADD CONSTRAINT local_admin_credentials_user_id_fkey FOREIGN KEY (user_id) REFERENCES public.users(id) ON DELETE CASCADE;


--
-- Name: observations observations_assignment_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.observations
    ADD CONSTRAINT observations_assignment_id_fkey FOREIGN KEY (assignment_id) REFERENCES public.assignments(id);


--
-- Name: oidc_identities oidc_identities_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.oidc_identities
    ADD CONSTRAINT oidc_identities_user_id_fkey FOREIGN KEY (user_id) REFERENCES public.users(id);


--
-- Name: provisioned_packages provisioned_packages_assignment_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.provisioned_packages
    ADD CONSTRAINT provisioned_packages_assignment_id_fkey FOREIGN KEY (assignment_id) REFERENCES public.assignments(id) ON DELETE CASCADE;


--
-- Name: score_awards score_awards_assignment_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.score_awards
    ADD CONSTRAINT score_awards_assignment_id_fkey FOREIGN KEY (assignment_id) REFERENCES public.assignments(id) ON DELETE CASCADE;


--
-- Name: score_awards score_awards_campaign_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.score_awards
    ADD CONSTRAINT score_awards_campaign_id_fkey FOREIGN KEY (campaign_id) REFERENCES public.campaigns(id) ON DELETE CASCADE;


--
-- Name: score_awards score_awards_event_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.score_awards
    ADD CONSTRAINT score_awards_event_id_fkey FOREIGN KEY (event_id) REFERENCES public.scoring_events(id) ON DELETE CASCADE;


--
-- Name: scoring_events scoring_events_assignment_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.scoring_events
    ADD CONSTRAINT scoring_events_assignment_id_fkey FOREIGN KEY (assignment_id) REFERENCES public.assignments(id) ON DELETE CASCADE;


--
-- Name: scoring_events scoring_events_campaign_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.scoring_events
    ADD CONSTRAINT scoring_events_campaign_id_fkey FOREIGN KEY (campaign_id) REFERENCES public.campaigns(id) ON DELETE CASCADE;


--
-- Name: security_events security_events_subject_user_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.security_events
    ADD CONSTRAINT security_events_subject_user_id_fkey FOREIGN KEY (subject_user_id) REFERENCES public.users(id);


--
-- Name: team_sessions team_sessions_campaign_id_team_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.team_sessions
    ADD CONSTRAINT team_sessions_campaign_id_team_id_fkey FOREIGN KEY (campaign_id, team_id) REFERENCES public.campaign_teams(campaign_id, team_id) ON DELETE CASCADE;


--
-- Name: team_tokens team_tokens_campaign_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.team_tokens
    ADD CONSTRAINT team_tokens_campaign_id_fkey FOREIGN KEY (campaign_id) REFERENCES public.campaigns(id) ON DELETE CASCADE;


--
-- Name: team_tokens team_tokens_campaign_id_team_id_fkey; Type: FK CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.team_tokens
    ADD CONSTRAINT team_tokens_campaign_id_team_id_fkey FOREIGN KEY (campaign_id, team_id) REFERENCES public.campaign_teams(campaign_id, team_id);


--
-- PostgreSQL database dump complete
--
SET search_path = public;
