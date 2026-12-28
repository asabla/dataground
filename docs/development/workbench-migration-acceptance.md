# Agent workbench migration acceptance

The prototype was approved on 29 October 2026. The production replacement was
reviewed through the built-in Browser using fictional data, a loopback reference
API, and a separate PostgreSQL-backed review API. These checks support removal
of the temporary classic presentation. They establish the agent workbench
interaction boundary, not complete product or runtime release acceptance.

| Journey | Observed evidence | Limit |
| --- | --- | --- |
| Create and configure a service | Reference API creation, retained revision draft, publication review, explicit route assignment, named routes and repeat invocations | Reference execution is deterministic; it is not native agent execution |
| Inspect runs and recover | Outcome and request views, exact run navigation, cancellation confirmation and completion, lifecycle return focus, retained recent location | Ambiguous responses and connection replacement also require the automated recovery tests |
| Answer and decide | PostgreSQL-backed question answer and approval denial, recorded receipt focus and list reconciliation | Synthetic runtime requests; this does not establish delivery to a native process |
| Inspect artifacts | Scope artifact list, originating run and service, explicit content read, verified fictional content, download availability and hide action | Review object storage is in memory; this is not production storage qualification |
| Manage lifecycle | Named-route withdrawal, blocked retirement while routes or runs remain, successful retirement after those prerequisites, return to the correct resource tab | Development authority and reference resources only |
| Discover related work | Explicit workspace relationship, service discovery, service creation, return path, server search beyond the initial 50 rows and empty search | Workspace files, notebooks and saved queries remain separate missing capabilities |
| Visual and keyboard behavior | Both themes, long names, visible focus, dialog dismissal and focus return, narrow 320-pixel workbench layout and keyboard search | Manual checks and automated accessibility tests do not establish complete WCAG conformance or representative-user acceptance |

Repository CI passed for the interaction changes in PR #415 and service search
in PR #416. The replacement has automated coverage for retained forms and exact
requests across resource navigation, denied and stale reads, scope and identity
replacement, request expiry, uncertain submissions, cancellation, direct links,
and publication, routing and retirement preconditions. During classic removal,
those cases move to the workbench views rather than retaining a second page
composition solely for tests. Resource-selection checks remain independently
tested and continue to gate publication, routing and invocation commands.

The retired presentation had its own navigation and stacked inspection pages.
The replacement uses one persistent shell, five service views and five run views.
The same public contracts, action permissions, content disclosure controls,
idempotency keys and command implementations remain in effect.

Release validation still requires representative-user task testing, complete
accessibility evaluation and the relevant real runtime evidence. Catalog, SQL,
notebook, job, persistent-assistant and administration journeys are not established
by this record. Governed source execution and workspace retention prerequisites
remain as described in the delivery ledger and canonical platform documents.

## Release journey evidence

[ADR-001](../architecture/decision-register.md#adr-001-hierarchical-and-optional-tenancy-boundaries) governs scope. [ADR-009–012](../architecture/decision-register.md#adr-009-interactions-may-have-several-simultaneous-controllers) govern control authority, transports and the shared workbench. Use the [versioned API](../../contracts/openapi/dataground-api.openapi.json) as the source for authorized resource reads and commands. The [journey backlog](https://github.com/asabla/dataground/issues/489) tracks this evidence independently of the prototype.

| Journey | Automated coverage in the functional workbench | Outstanding release evidence |
| --- | --- | --- |
| Connect and change scope | The memory-only development connection and [navigation tests](../../apps/workbench/src/workbench/NavigationJourney.browser.test.tsx) cover identity replacement, isolation-scoped links and stale reads. | Exercise the supported deployed sign-in, session expiry, sign-out and scope change with an exact identity profile. Verify denies and cleanup of retained sensitive state. |
| Recover exact work | The navigation journey covers direct service, revision, invocation and artifact reads, uncertain command replay and draft retention. Keyboard cases cover manual tab activation, focus restoration at an exact revision, and retrying an unavailable journal before announcing a confirmed empty history. | Verify reconnect and recovery from a fresh browser session against the deployed API. Confirm closed or withdrawn resources and authorized history behave through an upstream interruption. |
| Control or observe one interaction | [Approval](../../apps/workbench/src/approvals/ApprovalWorkflow.browser.test.tsx), [question](../../apps/workbench/src/questions/QuestionWorkflow.browser.test.tsx) and [inspection](../../apps/workbench/src/invocations/InvocationInspectionWorkflow.browser.test.tsx) browser tests exercise scoped request state and review feedback. | Use separate controller and observer sessions on one governed interaction. Confirm authority changes, ordered reconnect, racing decisions, cancellation and access revocation with the certified transports and native runtime. |
| Access critical tasks with assistive technology | Shared Storybook checks cover component interactions. Chromium Workbench journeys cover visible selection, focus return and retained commands. | Record exact screen-reader/browser pairs, keyboard-only journeys, 200% zoom and narrow reflow, reduced motion, RTL and high contrast. Exercise reconnect announcements and approval or destructive-action descriptions under the [frontend release gate](../implementation/verification-and-release-gates.md#frontend-and-design-system-gate). |

Use the [approved redesign delivery](../implementation/workbench-redesign-delivery.md) to track promotion of real journeys as their API and runtime dependencies land. Keep simulated fixtures and manual development review evidence labelled with their environments. For release evidence, record the source revision, exact browser and assistive-technology versions, deployment and runtime profile, observed results and reviewer.
