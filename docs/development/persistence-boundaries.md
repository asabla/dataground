# Persistence boundaries

One PostgreSQL repository owns transactions, command idempotency, claim fencing,
audit records and outbox writes. Consumers declare the methods they need and
composition roots bind those ports to the same repository.

| Consumer | Port and ownership |
| --- | --- |
| Durable API | The route ports in `internal/api/durable_ports.go` cover publication, invocation, artifact metadata, resource audit, operations, service and workspace resources, and discovery. Authorized publication keeps its callback inside the repository method. |
| Worker | The reconciler store owns claim and transition calls. Runtime, admission, cancellation and workspace drivers already accept their own scoped stores. The queued publication command uses its publication store for the complete claimed operation. |
| Artifact finalization and reads | The artifact package owns catalog and read ports. Installation, replay resolution and claim validation keep their existing transaction boundaries. |
| Audit delivery commands | The delivery and transport commands own the repository ports for their respective receipts and trust checks. Delivery stays in the audited repository operation. |

The architecture test checks production imports in the domain and lifecycle
packages. The pinned JSON Schema library is the domain package's external
validation dependency. PostgreSQL integration tests exercise durable replay,
atomic artifact catalog updates, publication authorization and audit snapshots.
