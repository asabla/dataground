# Design-system development

DataGround owns its semantic tokens, interaction contracts, status vocabulary, and product patterns. React Aria Components supplies accessible behavior for the initial React primitives, but its API is not the DataGround public component API. The workbench consumes `@dataground/ui` rather than importing that dependency directly.

## Package boundaries

`@dataground/tokens` owns DTCG source files, deterministic generation, four themes, three density modes, CSS variables, and type-safe token names. `@dataground/ui` owns framework-level accessible primitives and their styles. `@dataground/patterns` owns product-specific compositions with explicit state and callback contracts; its first consumers are agent-service creation, revision drafting, invocation approval, event timeline, artifact metadata, invocation status, and invocation composer workflows. Authorization, network requests, resource commands, and product state do not belong in these packages.

The Workbench service dashboard reads bounded authoritative pages for the active isolation domain,
rejects malformed, duplicate, or cross-domain resources, and keeps loading, empty, partial-error,
and retry states distinct. A newly created service is inserted into the current view immediately;
refresh remains authoritative, and continuation never widens the active scope.

The current `Button`, `StatusBadge`, controlled `TextField`, and native controlled `SelectField` primitives establish interaction, status, and accessible input conventions. `AgentServiceCreate` establishes a governed product identity without asking for runtime, provider, or sandbox configuration; the Workbench owns authority, exact isolation scope, request normalization, response validation, and same-key recovery. `ServiceRevisionDraft` binds that identity to one provider-neutral runtime profile, capability set, and optional input and output schemas while keeping publication and alias assignment separate; the Workbench validates exact scope and definition, retains the same command after uncertain acknowledgement, and presents accepted state only as an unpublished draft. `ApprovalRequest` composes the primitives without loading data or deciding authorization: the Workbench supplies the provider-neutral approval, authority result, recovery state, and commands. `QuestionRequest` presents bounded untrusted prompts, explicit single or multiple selections and permitted free text using semantic fieldsets, native choice controls and the shared multiline `TextField`. The Workbench owns request validation, authority, expiry and exact-answer retry; the pattern distinguishes recorded answers from runtime delivery and never treats an answer as an approval. `EventTimeline` renders already validated, ordered, and bounded provider-neutral event envelopes. The Workbench owns finite replay requests, scope validation, cursor confirmation, deduplication, and recovery; the pattern never opens a stream or interprets provider-native payloads. `ArtifactCard` renders governed descriptor state, sensitivity, integrity, and provenance without implying that artifact content is available; the Workbench owns the exact scoped metadata read and stale-response recovery. `InvocationStatus` keeps invocation and durable-operation observations distinct; the Workbench requires both exact-scope reads before enabling a new cancellation, confirms the irreversible command separately, retains one idempotency key when the cancellation outcome is uncertain, and exposes only a bounded set of authoritative artifact references for governed metadata inspection without loading content. The alias-withdrawal workflow uses the shared button and status primitives to confirm an exact route and version. It retains one command for uncertain-response recovery, rejects substituted receipts, and moves keyboard focus to confirmation and feedback; the API owns authority and routing. `InvocationResult` displays bounded JSON as plain text in a keyboard-scrollable region. Its explicit show/hide action preserves keyboard focus; the Workbench re-reads the existing authorized invocation resource, binds it to the observed service and revision, and clears content on hide, refresh, scope change, identity change, or unmount. Delayed responses cannot restore hidden results. `InvocationComposer` renders a normalized, closed flat schema with bounded strings, string enums, numbers, integers, and booleans and explicit service scope. The Workbench rejects unsupported schema semantics, decides authority, validates Unicode character limits and numeric bounds, omits blank optional fields, preserves typed values including false and zero, limits the complete serialized request to one MiB, submits the scoped command, and retains the exact request and idempotency key whenever acknowledgement is uncertain; the pattern never exposes provider or runtime controls.

The revision-draft pattern accepts an optional workbench-owned input editor. The
workbench owns template selection, schema validation and the disabled state;
the pattern hides the editor after creation and during exact-request recovery.
Its default remains the JSON field for other consumers. The prompt editor
recognizes only its exact bounded, closed-object schema and preserves other
schemas in JSON mode.

The publication pattern has a workbench-owned contract-review slot before its
confirmation controls. It hides that slot during submission and after confirmed
publication. The workbench owns bounded JSON disclosure, connection and revision
binding, and retained-request selection; the pattern does not interpret schemas.

### Optional properties in Workbench

Workbench type checking enables `exactOptionalPropertyTypes`, including the
shared component source it consumes. Optional request and decoded resource fields
represent absence: omit a key when it is not supplied, preserve valid empty
values, and include `null` only where the API contract permits it. Generated
contract types remain unchanged. For example, an omitted revision input schema
is distinct from an empty schema object.

Local reducer state, navigation state and presentation props may explicitly
allow `undefined` to clear a value or forward an unavailable callback or
observation. Declare that distinction in the type rather than widening a wire
contract. Shared UI wrappers omit undefined optional values when forwarding
them to stricter third-party component APIs.

## Resource tables

`DataTable` is the shared React Aria resource-grid primitive, first used by the
service directory. It provides named table, column and row-header semantics,
keyboard cell navigation, explicit row controls, horizontal overflow, loading
and empty content, and optional controlled sorting. The consumer supplies
validated items, stable row IDs and text labels, row-header columns, ordering,
pagination and action availability. The component does not infer authorization,
perform requests, select resources, or reorder data itself. Stale service rows
remain readable but their actions stay disabled until an authoritative refresh
succeeds. Resource IDs remain searchable without occupying a default table column.

## Token contract

Source files under `packages/tokens/src` target the [DTCG Format Module 2025.10](https://www.designtokens.org/tr/2025.10/format/) and [Color Module 2025.10](https://www.designtokens.org/tr/2025.10/color/). The repository compiler intentionally supports only the token types it emits: color, dimension, duration, font family, font weight, number, and whole-token aliases. Unsupported types fail generation instead of being guessed.

Foundation tokens describe palette, spacing, typography, radii, borders, motion, and layering. Theme files provide the same semantic color paths for night, light, high-contrast dark, and high-contrast light. Density files provide the same sizing paths for compact, standard, and comfortable modes. A missing path, unresolved alias, circular alias, type mismatch, malformed color, insufficient normal-text contrast for a declared semantic pair, or stale generated artifact fails verification.

Edit source token files, then regenerate and validate them:

```shell
pnpm tokens:generate
pnpm tokens:check
pnpm --filter @dataground/tokens test
```

Generated files under `packages/tokens/src/generated` are committed so consumers do not need a token compiler during development. Do not edit them directly.

Themes and densities are selected with `data-theme` and `data-density`. Root selection configures the application; scoped selection supports isolated documentation and migration surfaces. With no explicit theme, the system follows the light color-scheme preference and otherwise uses night. Reduced-motion media preferences replace non-essential transition durations with zero.

## Component contract

Shared components wrap accessible headless behavior behind DataGround-owned props, semantic styling, and tests. Follow the relevant [WAI-ARIA Authoring Practices](https://www.w3.org/WAI/ARIA/apg/) and the upstream [React Aria component documentation](https://react-aria.adobe.com/) while keeping upstream-specific state and types from leaking unnecessarily into product modules.

Every stable component needs a named owner, intentional variants, controlled-state behavior, keyboard and focus expectations, screen-reader behavior, Storybook stories, focused tests, and migration notes for breaking changes. Color is never the only status signal. Stable component accessibility violations are configured as Storybook test errors through the official [accessibility addon](https://storybook.js.org/docs/writing-tests/accessibility-testing).

Run Storybook for component work:

```shell
pnpm dev:design-system
pnpm --filter @dataground/ui test:stories
pnpm --filter @dataground/ui storybook:build
```

Storybook toolbar controls exercise every component across four themes and three densities. Meaningful interactive stories use `play` assertions so examples remain executable contracts. The story test command runs the stories in pinned headless Chromium and treats configured accessibility violations as errors. CI installs that browser explicitly. Browser tests and production Storybook builds are part of `pnpm verify`, which prevents broken stories, accessibility regressions, or undocumented imports from landing.

## Change discipline

Add a foundation token only when multiple semantic roles need the value. Add a semantic token when the role is stable across components and themes. Add a component token only when semantic roles cannot express a verified need. One-off product values remain local until evidence supports promotion.

Do not add a primitive only to complete an inventory. Introduce it with a real consumer, its contract surface, interaction evidence, and tests. Product patterns must preserve requested versus observed state, typed events, explainable authority, provenance, recovery, and unknown states from the platform specification.

The Workbench service-route browser uses semantic headings and a shared compact table with row actions. Refresh keeps keyboard focus; completion returns focus to the section heading only when a removed pagination or retry control would otherwise strand focus on the page body. Observation omits withdrawal controls. Pending or failed route reads disable mutation controls, while the server independently authorizes each read and command.

Route selection re-reads the chosen alias and exact revision before composing input. The Workbench keeps loading and failed selection explicit and never substitutes the newest history item for the route target. Route-list actions use the same loading and error guards as withdrawal; choosing another route cancels ownership of older read responses.

Revision history exposes explicit creation and reopening controls through optional callbacks. Loading or failed history disables those actions, and retired rows offer neither reopening nor retirement. The Workbench re-reads a selected revision, resumes draft publication or published routing review, and reads current alias preconditions before a separately confirmed route change.

The shared `ResourceAudit` pattern presents bounded lifecycle and policy decision records with explicit show, hide, refresh, and next-page controls. Its Storybook contract covers keyboard interaction, escaped record text, loading, denial, unavailability, and empty snapshots. The workbench owns authenticated reads, exact resource validation, and stale-response rejection; the shared pattern owns no authorization or data loading.

`SplitView` is owned by the shared UI package and used by run inspection. It
keeps its primary consumer mounted when the secondary pane opens or closes.
At container widths below 52rem, both panes stack and the resize handle is hidden.
At wider widths, a labelled separator adjusts the primary pane between 40 and
70 percent. Arrow keys move it; Home and End select the bounds. Pointer and touch
movement use the pinned [React Aria useMove](https://react-aria.adobe.com/useMove)
hook. The bounded, non-collapsible pane deliberately keeps run outcomes visible;
closing inspection uses the consumer's existing close control. The separator
exposes its value and controlled pane following the
[WAI-ARIA splitter semantics](https://www.w3.org/WAI/ARIA/apg/patterns/windowsplitter/).
The size stays in component memory and is not stored in browser persistence.
Keyboard, pointer, RTL, narrow layout and primary-form retention have executable
Storybook contracts; manual Browser review remains necessary for product layout.
