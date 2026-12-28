import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { readFile } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";

import Ajv2020 from "ajv/dist/2020.js";
import addFormats from "ajv-formats";

const repositoryRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");

async function readJson(relativePath) {
  const absolutePath = path.join(repositoryRoot, relativePath);
  return JSON.parse(await readFile(absolutePath, "utf8"));
}

const openApi = await readJson("contracts/openapi/dataground-api.openapi.json");
assert.equal(openApi.openapi, "3.1.2", "OpenAPI version must remain explicit");
assert.equal(
  openApi.jsonSchemaDialect,
  "https://json-schema.org/draft/2020-12/schema",
  "OpenAPI must use the repository JSON Schema dialect",
);
assert.equal(openApi.servers, undefined, "contracts must not embed a deployment endpoint");
assert.ok(Object.keys(openApi.paths).length > 0, "OpenAPI must define at least one path");
assert.deepEqual(
  openApi.security,
  [{ BearerAccessToken: [] }],
  "versioned API operations must inherit the bearer authentication requirement",
);
assert.deepEqual(
  openApi.components.securitySchemes?.BearerAccessToken,
  {
    type: "http",
    scheme: "bearer",
    bearerFormat: "JWT",
    description:
      "OIDC/OAuth access token. The deployment-owned authentication boundary validates issuer, audience, credential state, and isolation-domain membership before request processing.",
  },
  "the public bearer authentication contract is missing or inconsistent",
);
assert.equal(
  Object.values(openApi.components.securitySchemes ?? {}).some(
    (scheme) => scheme.type === "apiKey",
  ),
  false,
  "API-key authentication must remain disabled by default",
);

const operationMethods = new Set([
  "delete",
  "get",
  "head",
  "options",
  "patch",
  "post",
  "put",
  "trace",
]);
const mutationMethods = new Set(["delete", "patch", "post", "put"]);
const unscopedHealthRoutes = new Set(["/livez", "/readyz"]);
const operationIds = new Set();
const operations = new Map();

for (const [route, pathItem] of Object.entries(openApi.paths)) {
  assert.ok(route.startsWith("/"), `OpenAPI route ${route} must be absolute`);
  if (!unscopedHealthRoutes.has(route)) {
    assert.ok(
      route.startsWith("/v1/isolation-domains/{isolationDomainId}/"),
      `resource route ${route} must be isolation-domain scoped`,
    );
  }
  const pathOperations = Object.entries(pathItem).filter(([method]) =>
    operationMethods.has(method),
  );
  assert.ok(pathOperations.length > 0, `OpenAPI route ${route} needs an operation`);

  for (const [method, operation] of pathOperations) {
    assert.ok(operation.operationId, `${method.toUpperCase()} ${route} needs an operationId`);
    assert.ok(operation.responses, `${method.toUpperCase()} ${route} needs responses`);
    assert.ok(
      !operationIds.has(operation.operationId),
      `duplicate operationId ${operation.operationId}`,
    );
    if (unscopedHealthRoutes.has(route)) {
      assert.deepEqual(
        operation.security,
        [],
        `${method.toUpperCase()} ${route} must remain outside API authentication`,
      );
    } else {
      assert.equal(
        operation.security,
        undefined,
        `${method.toUpperCase()} ${route} must inherit the common authentication boundary`,
      );
      for (const status of ["401", "403", "503"]) {
        assert.ok(
          operation.responses[status],
          `${method.toUpperCase()} ${route} must document authentication status ${status}`,
        );
      }
    }
    if (mutationMethods.has(method)) {
      assert.ok(
        operation.parameters?.some(
          (parameter) => parameter.$ref === "#/components/parameters/IdempotencyKey",
        ),
        `${method.toUpperCase()} ${route} must require Idempotency-Key`,
      );
      assert.ok(
        operation.responses["415"],
        `${method.toUpperCase()} ${route} must document unsupported JSON media types`,
      );
    }
    operationIds.add(operation.operationId);
    operations.set(operation.operationId, `${method.toUpperCase()} ${route}`);
  }
}

const serializedContract = JSON.stringify(openApi);
for (const forbiddenName of [
  "gatewayAddress",
  "kubernetesCredentials",
  "providerApiKey",
  "sandboxPort",
]) {
  assert.ok(
    !serializedContract.includes(forbiddenName),
    `public contract exposes ${forbiddenName}`,
  );
}

const releaseManifest = await readJson("contracts/schemas/release-manifest.schema.json");
const authorizationAuditExport = await readJson(
  "contracts/schemas/authorization-audit-export.schema.json",
);
const operatorAuditExport = await readJson("contracts/schemas/operator-audit-export.schema.json");
const auditExportEnvelope = await readJson("contracts/schemas/audit-export-envelope.schema.json");
const auditExportDeliveryReceipt = await readJson(
  "contracts/schemas/audit-export-delivery-receipt.schema.json",
);
const auditExportDeliveryReceiptV2 = await readJson(
  "contracts/schemas/audit-export-delivery-receipt-v2.schema.json",
);
const auditExportDeliveryReceiptV3 = await readJson(
  "contracts/schemas/audit-export-delivery-receipt-v3.schema.json",
);
const auditExportDeliveryReceiptV4 = await readJson(
  "contracts/schemas/audit-export-delivery-receipt-v4.schema.json",
);
const auditExportDeliveryReceiptV5 = await readJson(
  "contracts/schemas/audit-export-delivery-receipt-v5.schema.json",
);
const auditExportDeliveryDestination = await readJson(
  "contracts/schemas/audit-export-delivery-destination.schema.json",
);
const auditExportDeliveryDestinationV2 = await readJson(
  "contracts/schemas/audit-export-delivery-destination-v2.schema.json",
);
const auditExportDeliveryDestinationV3 = await readJson(
  "contracts/schemas/audit-export-delivery-destination-v3.schema.json",
);
const auditExportRecipientTrust = await readJson(
  "contracts/schemas/audit-export-recipient-trust.schema.json",
);
const auditExportRecipientTrustV2 = await readJson(
  "contracts/schemas/audit-export-recipient-trust-v2.schema.json",
);
const auditExportEncryptedPackage = await readJson(
  "contracts/schemas/audit-export-encrypted-package.schema.json",
);
const auditExportRecipientProofingTrust = await readJson(
  "contracts/schemas/audit-export-recipient-proofing-trust.schema.json",
);
const auditExportRecipientIdentityProof = await readJson(
  "contracts/schemas/audit-export-recipient-identity-proof.schema.json",
);
const auditExportRecipientRevocationTrust = await readJson(
  "contracts/schemas/audit-export-recipient-revocation-trust.schema.json",
);
const auditExportRecipientProofRevocation = await readJson(
  "contracts/schemas/audit-export-recipient-proof-revocation.schema.json",
);
const auditExportWorkloadIdentityTrust = await readJson(
  "contracts/schemas/audit-export-workload-identity-trust.schema.json",
);
const auditExportWorkloadIdentityGrant = await readJson(
  "contracts/schemas/audit-export-workload-identity-grant.schema.json",
);
const auditExportWorkloadIdentityRevocationTrust = await readJson(
  "contracts/schemas/audit-export-workload-identity-revocation-trust.schema.json",
);
const auditExportWorkloadIdentityRevocation = await readJson(
  "contracts/schemas/audit-export-workload-identity-revocation.schema.json",
);
const auditExportRevocationSourceRegistry = await readJson(
  "contracts/schemas/audit-export-revocation-source-registry.schema.json",
);
const auditExportRevocationSourceCredential = await readJson(
  "contracts/schemas/audit-export-revocation-source-credential.schema.json",
);
assert.deepEqual(
  operatorAuditExport.$defs.safeMetadata.properties.transportContract.enum,
  [
    "dataground.audit-export-transport/s3-immutable/v1",
    "dataground.audit-export-transport/s3-immutable-mtls/v2",
    "dataground.audit-export-transport/s3-immutable-mtls-workload/v3",
  ],
  "operator audit transport metadata must remain closed and versioned",
);
assert.equal(
  releaseManifest.$schema,
  "https://json-schema.org/draft/2020-12/schema",
  "release manifest must use JSON Schema 2020-12",
);
assert.equal(
  releaseManifest.$id,
  "urn:dataground:schema:release-manifest:v0alpha1",
  "release manifest schema identity must be versioned",
);
assert.ok(
  releaseManifest.required.includes("schemaVersion"),
  "release manifests must identify their schema version",
);

const ajv = new Ajv2020({ allErrors: true, strict: false });
addFormats(ajv);
ajv.addSchema(openApi, "urn:dataground:openapi:v1");
const validateApprovalPage = ajv.compile({
  $ref: "urn:dataground:openapi:v1#/components/schemas/InvocationApprovalPage",
});
const approvalPage = await readJson("contracts/fixtures/valid/invocation-approval-page.json");
assert.equal(validateApprovalPage({ items: Array(100).fill(approvalPage.items[0]) }), true);
assert.equal(validateApprovalPage({ items: Array(101).fill(approvalPage.items[0]) }), false);
const validateQuestionPage = ajv.compile({
  $ref: "urn:dataground:openapi:v1#/components/schemas/InvocationQuestionPage",
});
const questionPage = await readJson("contracts/fixtures/valid/invocation-question-page.json");
assert.equal(validateQuestionPage({ items: Array(100).fill(questionPage.items[0]) }), true);
assert.equal(validateQuestionPage({ items: Array(101).fill(questionPage.items[0]) }), false);
const validateArtifactPage = ajv.compile({
  $ref: "urn:dataground:openapi:v1#/components/schemas/InvocationArtifactPage",
});
const artifactDescriptor = await readJson("contracts/fixtures/valid/artifact-descriptor.json");
assert.equal(validateArtifactPage({ items: [] }), true);
assert.equal(validateArtifactPage({ items: Array(100).fill(artifactDescriptor) }), true);
assert.equal(validateArtifactPage({ items: Array(101).fill(artifactDescriptor) }), false);
assert.equal(validateArtifactPage({ items: [artifactDescriptor], nextCursor: "" }), false);
assert.equal(validateArtifactPage({ items: [artifactDescriptor], content: "private" }), false);
const validateScopeRuns = ajv.compile({
  $ref: "urn:dataground:openapi:v1#/components/schemas/ScopeInvocationPage",
});
const scopeRun = {
  metadata: { ...artifactDescriptor.metadata, id: "inv_00000000000000000001" },
  serviceId: "svc_00000000000000000001",
  revisionId: "rev_00000000000000000001",
  operationId: "op_00000000000000000001",
  correlationId: "cor_test",
  alias: "stable",
  state: "failed",
  serviceName: "Quarterly analysis",
};
assert.equal(validateScopeRuns({ items: [scopeRun] }), true);
assert.equal(validateScopeRuns({ items: Array(101).fill(scopeRun) }), false);
assert.equal(validateScopeRuns({ items: [{ ...scopeRun, input: { prompt: "private" } }] }), false);
assert.equal(validateScopeRuns({ items: [scopeRun], nextCursor: "" }), false);
const validateScopeArtifacts = ajv.compile({
  $ref: "urn:dataground:openapi:v1#/components/schemas/ScopeArtifactPage",
});
const scopeArtifact = {
  ...artifactDescriptor,
  serviceId: scopeRun.serviceId,
  serviceName: scopeRun.serviceName,
  revisionId: scopeRun.revisionId,
};
assert.equal(validateScopeArtifacts({ items: [] }), true);
assert.equal(validateScopeArtifacts({ items: [scopeArtifact] }), true);
assert.equal(validateScopeArtifacts({ items: Array(101).fill(scopeArtifact) }), false);
assert.equal(
  validateScopeArtifacts({ items: [{ ...scopeArtifact, storageKey: "private" }] }),
  false,
);
assert.equal(validateScopeArtifacts({ items: [{ ...scopeArtifact, serviceName: "" }] }), false);
assert.equal(validateScopeArtifacts({ items: [scopeArtifact], nextCursor: "" }), false);
const validateResourceAuditPage = ajv.compile({
  $ref: "urn:dataground:openapi:v1#/components/schemas/ResourceAuditPage",
});
const auditPage = await readJson("contracts/fixtures/valid/resource-audit-page.json");
assert.equal(validateResourceAuditPage(auditPage), true);
assert.equal(validateResourceAuditPage({ ...auditPage, items: [] }), true);
assert.equal(
  validateResourceAuditPage({ ...auditPage, items: Array(100).fill(auditPage.items[0]) }),
  true,
);
assert.equal(
  validateResourceAuditPage({ ...auditPage, items: Array(101).fill(auditPage.items[0]) }),
  false,
);
for (const field of ["safeMetadata", "sequence", "payload", "snapshot"]) {
  assert.equal(
    validateResourceAuditPage({
      ...auditPage,
      items: [{ ...auditPage.items[0], [field]: "private" }],
    }),
    false,
  );
}
assert.equal(validateResourceAuditPage({ ...auditPage, nextCursor: "1:1234" }), false);
assert.equal(
  validateResourceAuditPage({ ...auditPage, schemaVersion: "dataground.resource-audit-page/v2" }),
  false,
);
const validateReleaseManifest = ajv.compile(releaseManifest);
ajv.addSchema(authorizationAuditExport);
ajv.addSchema(operatorAuditExport);
const validateAuthorizationAuditExport = ajv.getSchema(authorizationAuditExport.$id);
const validateOperatorAuditExport = ajv.getSchema(operatorAuditExport.$id);
const validateAuditExportEnvelope = ajv.compile(auditExportEnvelope);
const validateAuditExportDeliveryReceipt = ajv.compile(auditExportDeliveryReceipt);
const validateAuditExportDeliveryReceiptV2 = ajv.compile(auditExportDeliveryReceiptV2);
const validateAuditExportDeliveryReceiptV3 = ajv.compile(auditExportDeliveryReceiptV3);
const validateAuditExportDeliveryReceiptV4 = ajv.compile(auditExportDeliveryReceiptV4);
const validateAuditExportDeliveryReceiptV5 = ajv.compile(auditExportDeliveryReceiptV5);
const validateAuditExportDeliveryDestination = ajv.compile(auditExportDeliveryDestination);
const validateAuditExportDeliveryDestinationV2 = ajv.compile(auditExportDeliveryDestinationV2);
const validateAuditExportDeliveryDestinationV3 = ajv.compile(auditExportDeliveryDestinationV3);
const validateAuditExportRecipientTrust = ajv.compile(auditExportRecipientTrust);
const validateAuditExportRecipientTrustV2 = ajv.compile(auditExportRecipientTrustV2);
const validateAuditExportEncryptedPackage = ajv.compile(auditExportEncryptedPackage);
const validateAuditExportRecipientProofingTrust = ajv.compile(auditExportRecipientProofingTrust);
const validateAuditExportRecipientIdentityProof = ajv.compile(auditExportRecipientIdentityProof);
const validateAuditExportRecipientRevocationTrust = ajv.compile(
  auditExportRecipientRevocationTrust,
);
const validateAuditExportRecipientProofRevocation = ajv.compile(
  auditExportRecipientProofRevocation,
);
const validateAuditExportWorkloadIdentityTrust = ajv.compile(auditExportWorkloadIdentityTrust);
const validateAuditExportWorkloadIdentityGrant = ajv.compile(auditExportWorkloadIdentityGrant);
const validateAuditExportWorkloadIdentityRevocationTrust = ajv.compile(
  auditExportWorkloadIdentityRevocationTrust,
);
const validateAuditExportWorkloadIdentityRevocation = ajv.compile(
  auditExportWorkloadIdentityRevocation,
);
const validateAuditExportRevocationSourceRegistry = ajv.compile(
  auditExportRevocationSourceRegistry,
);
const validateAuditExportRevocationSourceCredential = ajv.compile(
  auditExportRevocationSourceCredential,
);
const fixtureManifest = await readJson("contracts/fixtures/manifest.json");
const semanticParity = await readJson("contracts/fixtures/semantic-parity.json");
const fixturesByFile = new Map(fixtureManifest.fixtures.map((fixture) => [fixture.file, fixture]));
for (const [cases, schema] of [
  [semanticParity.events, "EventEnvelope"],
  [[{ file: semanticParity.pendingQuestion, valid: true }], "InvocationQuestion"],
  [semanticParity.questionAnswers, "AnswerInvocationQuestionRequest"],
]) {
  for (const { file, valid } of cases) {
    const fixture = fixturesByFile.get(file);
    assert.deepEqual(
      { schema: fixture?.schema, valid: fixture?.valid },
      { schema, valid },
      `semantic fixture ${file} must match the canonical fixture manifest`,
    );
  }
}
const validRecipientTrustFixture = await readJson(
  "contracts/fixtures/valid/audit-export-recipient-trust.json",
);
const validRecipientProofingTrustFixture = await readJson(
  "contracts/fixtures/valid/audit-export-recipient-proofing-trust.json",
);
const validRecipientRevocationTrustFixture = await readJson(
  "contracts/fixtures/valid/audit-export-recipient-revocation-trust.json",
);
const validDeliveryDestinationFixture = await readJson(
  "contracts/fixtures/valid/audit-export-delivery-destination.json",
);
const validWorkloadDestinationFixture = await readJson(
  "contracts/fixtures/valid/audit-export-delivery-destination-workload.json",
);
const validWorkloadIdentityTrustFixture = await readJson(
  "contracts/fixtures/valid/audit-export-workload-identity-trust.json",
);
const validWorkloadIdentityRevocationTrustFixture = await readJson(
  "contracts/fixtures/valid/audit-export-workload-identity-revocation-trust.json",
);

for (const fixture of fixtureManifest.fixtures) {
  const value = await readJson(`contracts/fixtures/${fixture.file}`);
  let validate;
  if (fixture.document === "release-manifest") {
    validate = validateReleaseManifest;
  } else if (fixture.document === "authorization-audit-export") {
    validate = validateAuthorizationAuditExport;
  } else if (fixture.document === "operator-audit-export") {
    validate = validateOperatorAuditExport;
  } else if (fixture.document === "audit-export-envelope") {
    validate = validateAuditExportEnvelope;
  } else if (fixture.document === "audit-export-delivery-receipt") {
    validate = validateAuditExportDeliveryReceipt;
  } else if (fixture.document === "audit-export-delivery-receipt-v2") {
    validate = validateAuditExportDeliveryReceiptV2;
  } else if (fixture.document === "audit-export-delivery-receipt-v3") {
    validate = validateAuditExportDeliveryReceiptV3;
  } else if (fixture.document === "audit-export-delivery-receipt-v4") {
    validate = validateAuditExportDeliveryReceiptV4;
  } else if (fixture.document === "audit-export-delivery-receipt-v5") {
    validate = validateAuditExportDeliveryReceiptV5;
  } else if (fixture.document === "audit-export-delivery-destination") {
    validate = validateAuditExportDeliveryDestination;
  } else if (fixture.document === "audit-export-delivery-destination-v2") {
    validate = validateAuditExportDeliveryDestinationV2;
  } else if (fixture.document === "audit-export-delivery-destination-v3") {
    validate = validateAuditExportDeliveryDestinationV3;
  } else if (fixture.document === "audit-export-recipient-trust") {
    validate = validateAuditExportRecipientTrust;
  } else if (fixture.document === "audit-export-recipient-trust-v2") {
    validate = validateAuditExportRecipientTrustV2;
  } else if (fixture.document === "audit-export-encrypted-package") {
    validate = validateAuditExportEncryptedPackage;
  } else if (fixture.document === "audit-export-recipient-proofing-trust") {
    validate = validateAuditExportRecipientProofingTrust;
  } else if (fixture.document === "audit-export-recipient-identity-proof") {
    validate = validateAuditExportRecipientIdentityProof;
  } else if (fixture.document === "audit-export-recipient-revocation-trust") {
    validate = validateAuditExportRecipientRevocationTrust;
  } else if (fixture.document === "audit-export-recipient-proof-revocation") {
    validate = validateAuditExportRecipientProofRevocation;
  } else if (fixture.document === "audit-export-workload-identity-trust") {
    validate = validateAuditExportWorkloadIdentityTrust;
  } else if (fixture.document === "audit-export-workload-identity-grant") {
    validate = validateAuditExportWorkloadIdentityGrant;
  } else if (fixture.document === "audit-export-workload-identity-revocation-trust") {
    validate = validateAuditExportWorkloadIdentityRevocationTrust;
  } else if (fixture.document === "audit-export-workload-identity-revocation") {
    validate = validateAuditExportWorkloadIdentityRevocation;
  } else if (fixture.document === "audit-export-revocation-source-registry") {
    validate = validateAuditExportRevocationSourceRegistry;
  } else if (fixture.document === "audit-export-revocation-source-credential") {
    validate = validateAuditExportRevocationSourceCredential;
  } else {
    validate = ajv.compile({
      $ref: `urn:dataground:openapi:v1#/components/schemas/${fixture.schema}`,
    });
  }
  const actual = validate(value);
  assert.equal(
    actual,
    fixture.valid,
    `${fixture.file} expected valid=${fixture.valid}; ${ajv.errorsText(validate.errors)}`,
  );
  if (
    (fixture.document === "authorization-audit-export" ||
      fixture.document === "operator-audit-export") &&
    fixture.valid
  ) {
    const digest = createHash("sha256").update(JSON.stringify(value.content)).digest("hex");
    assert.equal(
      value.contentSha256,
      `sha256:${digest}`,
      `${fixture.file} must bind its canonical content bytes`,
    );

    if (fixture.document === "audit-export-delivery-receipt-v4") {
      const destinationDigest = createHash("sha256")
        .update(`${JSON.stringify(validDeliveryDestinationFixture)}\n`)
        .digest("hex");
      const objectDigest = validDeliveryDestinationFixture.objectKey
        .split("/")
        .at(-1)
        .replace(/\.json$/, "");
      assert.equal(
        value.content.destinationSha256,
        `sha256:${destinationDigest}`,
        `${fixture.file} must bind the destination fixture`,
      );
      assert.equal(
        value.content.encryptedPackageSha256,
        `sha256:${objectDigest}`,
        `${fixture.file} and destination must bind the same encrypted package`,
      );
      assert.equal(value.content.deliveryId, validDeliveryDestinationFixture.deliveryId);
      assert.equal(
        value.content.isolationDomainId,
        validDeliveryDestinationFixture.isolationDomainId,
      );
      assert.equal(value.content.recipientId, validDeliveryDestinationFixture.recipientId);
    }
  }
  if (fixture.document === "audit-export-envelope" && fixture.valid) {
    const digest = createHash("sha256")
      .update(`${JSON.stringify(value.export)}\n`)
      .digest("hex");
    assert.equal(
      value.exportSha256,
      `sha256:${digest}`,
      `${fixture.file} must bind its canonical export bytes`,
    );
  }
  if (
    (fixture.document === "audit-export-delivery-receipt" ||
      fixture.document === "audit-export-delivery-receipt-v2" ||
      fixture.document === "audit-export-delivery-receipt-v3" ||
      fixture.document === "audit-export-delivery-receipt-v4" ||
      fixture.document === "audit-export-delivery-receipt-v5") &&
    fixture.valid
  ) {
    const digest = createHash("sha256").update(JSON.stringify(value.content)).digest("hex");
    assert.equal(
      value.contentSha256,
      `sha256:${digest}`,
      `${fixture.file} must bind its canonical content bytes`,
    );
  }
  if (fixture.document === "audit-export-recipient-identity-proof" && fixture.valid) {
    const digest = createHash("sha256").update(JSON.stringify(value.content)).digest("hex");
    assert.equal(
      value.contentSha256,
      `sha256:${digest}`,
      `${fixture.file} must bind its canonical content bytes`,
    );
    const recipientTrustDigest = createHash("sha256")
      .update(`${JSON.stringify(validRecipientTrustFixture)}\n`)
      .digest("hex");
    assert.equal(
      value.content.recipientTrustProfileSha256,
      `sha256:${recipientTrustDigest}`,
      `${fixture.file} must bind the recipient trust fixture`,
    );
    const proofingTrustDigest = createHash("sha256")
      .update(`${JSON.stringify(validRecipientProofingTrustFixture)}\n`)
      .digest("hex");
    assert.equal(
      value.proofingTrustProfileSha256,
      `sha256:${proofingTrustDigest}`,
      `${fixture.file} must bind the proofing trust fixture`,
    );
  }
  if (fixture.document === "audit-export-recipient-proof-revocation" && fixture.valid) {
    const digest = createHash("sha256").update(JSON.stringify(value.content)).digest("hex");
    assert.equal(
      value.contentSha256,
      `sha256:${digest}`,
      `${fixture.file} must bind its canonical content bytes`,
    );
    const proofingTrustDigest = createHash("sha256")
      .update(`${JSON.stringify(validRecipientProofingTrustFixture)}\n`)
      .digest("hex");
    assert.equal(
      value.content.proofingTrustProfileSha256,
      `sha256:${proofingTrustDigest}`,
      `${fixture.file} must bind the proofing trust fixture`,
    );
    const revocationTrustDigest = createHash("sha256")
      .update(`${JSON.stringify(validRecipientRevocationTrustFixture)}\n`)
      .digest("hex");
    assert.equal(
      value.revocationTrustProfileSha256,
      `sha256:${revocationTrustDigest}`,
      `${fixture.file} must bind the revocation trust fixture`,
    );
  }
  if (fixture.document === "audit-export-workload-identity-grant" && fixture.valid) {
    const digest = createHash("sha256").update(JSON.stringify(value.content)).digest("hex");
    assert.equal(
      value.contentSha256,
      `sha256:${digest}`,
      `${fixture.file} must bind its canonical content bytes`,
    );
    const trustDigest = createHash("sha256")
      .update(`${JSON.stringify(validWorkloadIdentityTrustFixture)}\n`)
      .digest("hex");
    assert.equal(
      value.issuerTrustProfileSha256,
      `sha256:${trustDigest}`,
      `${fixture.file} must bind the workload identity trust fixture`,
    );
  }
  if (fixture.document === "audit-export-workload-identity-revocation" && fixture.valid) {
    const digest = createHash("sha256").update(JSON.stringify(value.content)).digest("hex");
    assert.equal(
      value.contentSha256,
      `sha256:${digest}`,
      `${fixture.file} must bind its canonical content bytes`,
    );
    const issuerTrustDigest = createHash("sha256")
      .update(`${JSON.stringify(validWorkloadIdentityTrustFixture)}\n`)
      .digest("hex");
    assert.equal(
      value.content.workloadIdentityTrustProfileSha256,
      `sha256:${issuerTrustDigest}`,
      `${fixture.file} must bind the workload identity trust fixture`,
    );
    const revocationTrustDigest = createHash("sha256")
      .update(`${JSON.stringify(validWorkloadIdentityRevocationTrustFixture)}\n`)
      .digest("hex");
    assert.equal(
      value.revocationTrustProfileSha256,
      `sha256:${revocationTrustDigest}`,
      `${fixture.file} must bind the workload identity revocation trust fixture`,
    );
  }
  if (fixture.document === "audit-export-delivery-receipt-v5" && fixture.valid) {
    const destinationDigest = createHash("sha256")
      .update(`${JSON.stringify(validWorkloadDestinationFixture)}\n`)
      .digest("hex");
    const objectDigest = validWorkloadDestinationFixture.objectKey
      .split("/")
      .at(-1)
      .replace(/\.json$/, "");
    assert.equal(value.content.destinationSha256, `sha256:${destinationDigest}`);
    assert.equal(value.content.encryptedPackageSha256, `sha256:${objectDigest}`);
    assert.equal(value.content.deliveryId, validWorkloadDestinationFixture.deliveryId);
    assert.equal(
      value.content.isolationDomainId,
      validWorkloadDestinationFixture.isolationDomainId,
    );
    assert.equal(value.content.recipientId, validWorkloadDestinationFixture.recipientId);
  }
}

const baseline = await readJson("contracts/compatibility/v1-baseline.json");
for (const [operationId, signature] of Object.entries(baseline.operations)) {
  assert.equal(
    operations.get(operationId),
    signature,
    `breaking operation change for ${operationId}; introduce a new major API instead of changing the baseline`,
  );
}
for (const [schemaName, published] of Object.entries(baseline.schemas)) {
  const schema = openApi.components.schemas[schemaName];
  assert.ok(schema, `published schema ${schemaName} was removed`);
  for (const property of published.properties) {
    assert.ok(
      schema.properties?.[property],
      `published property ${schemaName}.${property} was removed`,
    );
  }
  for (const property of published.required) {
    assert.ok(
      schema.required?.includes(property),
      `required property ${schemaName}.${property} became ambiguous`,
    );
  }
  const newlyRequired = (schema.required ?? []).filter(
    (property) => !published.required.includes(property),
  );
  assert.deepEqual(
    newlyRequired,
    [],
    `breaking required properties added to ${schemaName}: ${newlyRequired.join(", ")}`,
  );
}
for (const [location, publishedValues] of Object.entries(baseline.enums)) {
  const [schemaName, propertyName] = location.split(".");
  assert.deepEqual(
    openApi.components.schemas[schemaName].properties[propertyName].enum,
    publishedValues,
    `breaking enum change for ${location}; use the existing unknown state or introduce a new major API`,
  );
}
for (const [schemaName, pattern] of Object.entries(baseline.patterns)) {
  assert.equal(
    openApi.components.schemas[schemaName].pattern,
    pattern,
    `breaking identifier pattern change for ${schemaName}`,
  );
}
for (const [location, constant] of Object.entries(baseline.constants)) {
  const [schemaName, propertyName] = location.split(".");
  assert.equal(
    openApi.components.schemas[schemaName].properties[propertyName].const,
    constant,
    `breaking version constant change for ${location}`,
  );
}

console.log(
  `contract checks passed (${fixtureManifest.fixtures.length} fixtures, ${baseline.operations ? Object.keys(baseline.operations).length : 0} frozen operations)`,
);
