# Prompt SDK (Go)

A lightweight Go SDK for building Prompt services.

## What it provides

- Keycloak-based authentication middleware for Gin with role-aware access control
- Cross-phase tutor team scoping: one read gate, one write policy, one tutor table shape
- Standardized HTTP endpoints for course phase config/copy flows
- Resolution helpers to fetch and merge data from the Prompt Core and other services
- Shared domain models used across Prompt services
- Distributed tracing with OpenTelemetry and structured request logs, both wired by `Bootstrap`
- Utilities: CORS, environment variables, DB rollback helper, JSON fetching, and custom validators

## Installation

Install via your Go module tooling (module path: github.com/prompt-edu/prompt-sdk). Go 1.26+ is required.

## Usage overview (high level)

1. Initialize authentication once at startup by providing Keycloak base URL, realm, and the Prompt Core base URL.

2. Protect Gin routes with the provided role-aware middleware. For course-phase roles, routes must include the path parameter `:coursePhaseID`.

3. Read the authenticated user from the Gin context; the SDK attaches a token-derived user struct with roles and per-course-phase information.

4. Use standardized endpoints from `promptTypes` to expose consistent module behavior (e.g., a GET config endpoint and a POST copy endpoint).

5. Use resolution helpers to fetch external data and merge it into your responses. Remote services are expected to return JSON that contains a named key corresponding to the expected DTO name.

## Authentication and roles

- Global roles (from Keycloak token): "PROMPT_Admin", "PROMPT_Lecturer"
- Course-phase roles (resolved via Core using `:coursePhaseID`): "Lecturer", "Editor", "Student"
- The Admins of the course's org count as "Lecturer": Core sends the org's Admin roles with the course roles, and omits them for a course without an org
- Custom roles supported via a prefix provided by Core; any additional role names can be checked against that prefix
- The middleware verifies standard OIDC fields and attaches a token user to the request context
- Missing or invalid credentials are rejected with 401; an authenticated user without an allowed role is rejected with 403
- Service-to-service routes use `serviceAuth`: `ParseKeys` reads per-service shared secrets (`service1:key1,service2:key2`, a service may repeat for key rotation), `Middleware` checks a service-name and a token header in constant time, and `ServiceName` returns the authenticated service and whether `Middleware` set one. `ParseKeys` warns about every entry it drops and every key listed under two services, without logging the key

## Tutor team scoping

A tutor is a course editor recorded as responsible for one or more teams of a course phase. The
`tutorscope` package owns that access control for every phase service that models teams, so all of
them behave the same way. A module that consumes a team with tutor input does not have to know which
phase produced it.

- `tutorscope.TeamsMiddleware(resolver)` resolves every team of the tutor onto the request. Handlers
  narrow their responses with `tutorscope.TeamIDs(c)`. Once the phase has tutors it fails **closed**:
  an editor who is none of them, including one whose token carries no university login, is denied
  with 403. In a phase without tutors editors keep full read access. `tutorscope.Middleware(resolver)`
  is the same gate for a resolver that returns one team per tutor. `tutorscope.TeamID(c)` is
  deprecated: for a tutor of several teams it reports only the first, so it shows less, never more.
- `tutorscope.AuthorizeWrite(c)` resolves the same request into a write scope and fails **closed**.
  Admins and course lecturers write any team; an editor with exactly one resolved tutor team is
  confined to it; everyone else is denied, including a tutor of several teams, because a write scope
  and its guard cover a single team. In a phase without tutors editors therefore read every team but write
  none: reusing the read gate for writes would hand them write access to every team of the phase.

Apply a confined scope inside the mutating statement rather than reading the current team first, so
authorization and mutation are atomic:

```go
access, err := tutorscope.AuthorizeWrite(c)
if err != nil {
    // ErrWriteDenied -> 403, ErrNotAuthenticated -> 401,
    // ErrScopingNotApplied / ErrCourseRolesNotResolved -> 500
    handleAuthError(c, err)
    return
}
if !access.AllowsTeam(targetTeam) {
    // a tutor may not write into a team that is not theirs
    handleAuthError(c, tutorscope.ErrWriteDenied)
    return
}

rows, err := queries.MoveParticipant(ctx, MoveParticipantParams{
    TeamID:         targetTeam,
    ExpectedTeamID: access.Guard(),           // NULL when unrestricted
})
// rows == 0 for a confined caller means the row moved out of their team: ErrWriteDenied
```

Never skip the error check: on any failure `AuthorizeWrite` returns the zero `Access`, which grants
nothing, but only if you actually stop.

Routes using `AuthorizeWrite` must **not** list `PromptLecturer` among their allowed roles. The
authentication middleware admits such a caller on that global role alone, before it resolves who
they are in this course, which leaves a course lecturer indistinguishable from a tutor;
`AuthorizeWrite` reports that as `ErrCourseRolesNotResolved`. Course lecturers are unaffected by
dropping it: they are admitted through `CourseLecturer`.

Supply the tutor lookup either by implementing `tutorscope.TeamsResolver` (or the single-team
`tutorscope.Resolver`) over your own queries, or with `tutorscope.NewPgxTeamsResolver(pool)` (or
`tutorscope.NewPgxResolver(pool)`) against a `tutor` table with the canonical shape documented on
those constructors. The teams resolver also reads a table or view with one row per tutor and team, and skips rows
whose `team_id` is `NULL`, as a `LEFT JOIN` view produces them. Store logins as `tutorscope.NormalizeLogin` returns them, and store `NULL` rather than
the empty string for a tutor without a login.

A custom resolver answers a login that belongs to no tutor with `tutorscope.ErrNotATutor` when the
phase has tutors, and with `pgx.ErrNoRows` when it has none. A teams resolver that returns an empty
list, or a list that contains `uuid.Nil`, is treated like `ErrNotATutor`, and so is a single-team
resolver that returns `uuid.Nil`. It receives an empty login for a token
without one and must never match it to a row. A resolver that only returns `pgx.ErrNoRows` keeps the
old fail-open reads.

## Resolution helpers

- Describe where to fetch supplemental data (base URL, endpoint path, course phase ID, expected DTO name)
- Resolve for a single participation, for all participations, or for the entire course phase
- Merge resolved data into metadata maps for consistent downstream usage
- Read a course phase from core with `FetchCoursePhase` (its course, name and phase type) instead of calling core's route directly

## AI server

The `ai` package is the contract between a phase service and the AI server, which is the only
component that talks to the model provider. The AI server reads the same constants and types.

- Every model call carries the user's Keycloak token, the phase service's name and key from the AI
  server's `AI_SERVICE_KEYS` (`X-Prompt-Service`, `X-Prompt-Service-Token`), the course phase's
  own Logos key (`X-Prompt-Provider-Key`), and an `ai.Call` with the feature
  (`<service>.<feature>`, which sets the retention), the optional template and template version,
  and the course participations the call is about (at most 100)
- `ai.NewClientFromEnv(serviceName)` reads `AI_ENABLED`, `SERVER_AI_HOST` and `AI_SERVICE_KEY`. It
  returns nil while AI is off or misconfigured, so a phase hides its AI surfaces on a nil client and
  while `Healthy` reports false
- `ChatCompletion` sends an OpenAI chat completion and returns the answer unread, so a streamed
  answer passes through; `ai.CallID` reads the recorded call from it. `Transport` and `BaseURL` serve
  a stock OpenAI client instead, and `SetHeaders` an `httputil.ReverseProxy`
- `PostEvent` reports what the user did with the output (`shown`, `accepted`, `edited` with an edit
  distance, `rejected`), naming what it was applied to as `targetId`
- A call or event the AI server would refuse fails before it is sent

## Standard endpoints

- Config endpoint: uniform GET endpoint to report whether required configuration elements are present for a course phase
- Copy endpoint: uniform POST endpoint to copy internal state from one course phase to another

## Shared domain models

- Reusable types for people, students, teams, gender, study degrees, and generic metadata maps
- Intended as cross-service contracts to keep modules in sync

## Utilities and validation

- CORS middleware; environment helper; DB transaction rollback helper; simple JSON fetch helper
- Error responses: `utils.HandleError` sends a `utils.ErrorResponse` (`{"error": "..."}`), which swagger annotations can reference as the failure body
- Validation integrated with Gin: matriculation numbers and university logins (TUM ID format)

## Tracing

`Bootstrap` traces a service without any code in the service: every request is a span, every
database query and every outgoing HTTP call a child span, and the trace context travels to the
called service in the `traceparent` header. One trace therefore shows a request across all PROMPT
services.

Tracing is off until `OTEL_EXPORTER_OTLP_ENDPOINT` points at an OTLP endpoint such as Jaeger
(`http://jaeger:4318`). `OTEL_TRACES_SAMPLER` and `OTEL_TRACES_SAMPLER_ARG` control how much is
recorded; the default records everything.

- Every response carries its trace ID in the `X-Trace-Id` header. Paste it into the Jaeger search.
  With a sampler that records only a share of the requests, Jaeger has the trace only if the
  request was sampled; the log lines carry the `trace_id` either way.
- Spans carry the user ID, the user's roles and the course phase ID. Names, e-mail addresses and
  query arguments are never recorded.
- `/info`, `/hello`, `/health` and CORS preflights are not traced.

Add a span around a piece of your own logic where the automatic ones are too coarse, for example
a matching run or a batch of e-mails:

```go
ctx, span := tracing.Start(c, "match students to teams")
defer span.End()

teams, err := queries.GetTeams(ctx, coursePhaseID) // shows up below the new span
```

Three rules keep a trace in one piece:

1. Pass a context on. `c` (the `*gin.Context`), `c.Request.Context()` and anything derived from
   them all work. `context.Background()` starts a new, unrelated trace.
2. Call other services with `tracing.NewHTTPClient` and `http.NewRequestWithContext`.
3. For work that outlives the request, such as a goroutine started by a handler, take
   `tracing.Detach(c)` before starting it. It keeps the trace and drops the request's
   cancellation.

A service that does not use `Bootstrap` wires the same pieces itself:

```go
defer promptSDK.InitTelemetry("core")()

conn, err := tracing.NewPool(ctx, databaseURL)

router := gin.New()
router.Use(tracing.Middleware("core")...)
```

## Logging

Services log one JSON object per line with logrus; `LOG_FORMAT=text` gives readable output for
local development. Every line carries the `service` name.

The tracing middleware writes one line per request with `method`, `route`, `status`,
`duration_ms`, `user_id`, `course_phase_id` and `trace_id`. A request that fails with a 5xx is logged as an error
together with the error passed to `utils.HandleError`, so a handler reports a failure by calling
`HandleError` and does not log it a second time. A 4xx is logged as info.

The response of a 5xx carries the status text only (`{"error": "Internal Server Error"}`), never
the cause. A 4xx still answers with the error text.

## Upgrading to the tracing release

This release changes exported signatures within v1. Adapt a service as follows:

- `ServiceOptions.SentryDSNEnv` is gone, as is `utils.InitSentry`. Remove the field and the
  `SENTRY_*` variables.
- These functions take a `context.Context` as their first argument: `FetchJSON`,
  `ResolveParticipation`, `ResolveCoursePhaseData`, `ResolveAllParticipations`,
  `FetchAndMergeParticipationsWithResolutions`, `FetchAndMergeCourseParticipationWithResolution`,
  `FetchAndMergeCoursePhaseWithResolution`, and in `keycloakCoreRequests`
  `SendCoursePhaseRoleMappingRequest`, `SendIsStudentRequest` and `GetSubjectIdentifiers`. Pass
  the context of the request being handled.
- `utils.HandleError` no longer sends the error text of a 5xx to the client. Clients that showed
  it now get the status text; the cause is on the request log line and in the trace.
- Logs are JSON by default. Set `LOG_FORMAT=text` locally if you prefer the old look.

## Testing

Run your standard Go tests within the module (for example with your usual tooling).

`testutils.SetupTestDBWithMigrations` starts a Postgres testcontainer, applies a service's `*.up.sql` migrations in version order, then loads optional seed files, so tests run against the production schema. Seed files hold only data:

```go
testDB, cleanup, err := testutils.SetupTestDBWithMigrations(ctx, "../db/migration",
	func(conn *pgxpool.Pool) *db.Queries { return db.New(conn) },
	"../database_dumps/course_test.sql")
```

Paths are relative to the test's package directory. `testutils.SetupTestDB` still loads a single SQL file with schema and data.

## Releases

Releases are automated with [semantic-release](https://semantic-release.gitbook.io/). There is no
tag or GitHub release to create by hand.

PR titles follow [Conventional Commits](https://www.conventionalcommits.org/), and the squash merge
turns the title into the commit on `main`. After every merge to `main` and once the tests pass, the
release job reads the commits since the last `vX.Y.Z` tag and decides the next version:

| Commit                                   | Release | Example                                     |
| ---------------------------------------- | ------- | ------------------------------------------- |
| `fix:`, `perf:`                          | patch   | `fix(auth): reject tokens without a subject` |
| `feat:`                                  | minor   | `feat(ai): add a streaming chat client`      |
| `feat!:` or a `BREAKING CHANGE:` footer  | major   | `feat!: drop the deprecated TeamID helper`   |
| `chore:`, `docs:`, `ci:`, `refactor:`, … | none    | `docs: explain tutor team scoping`           |

When a release is due, the job pushes the tag and creates a GitHub release with generated notes;
Go modules need nothing else. A major release (`v2.0.0`) is only installable once the module path
ends in `/v2`, so that change must land in the same PR. A `PR Title` check rejects titles that do
not follow the format. Both the release and the PR title workflows are shared across the
organization and live in [prompt-edu/.github](https://github.com/prompt-edu/.github); this repo
only calls them and keeps its own `.releaserc.json`.

## License

MIT © TUM Applied Education Technologies — see the LICENSE file.
