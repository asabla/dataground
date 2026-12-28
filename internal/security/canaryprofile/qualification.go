package canaryprofile

const (
	QualificationVersion       = "0.1.12"
	QualificationManifest      = "deploy/openshell/credential-evidence/0.1.12-candidate.json"
	QualificationManifestSHA   = "c2217b1aa2d68e527e0c541c65f84b1b89918e3d5a8fa5fdef3c3ac683527bb6"
	QualificationArchive       = "deploy/openshell/credential-evidence/0.1.12-inputs/"
	QualificationTopology      = "deploy/openshell/credential-evidence/0.1.12-qualification/"
	QualificationProviderPath  = QualificationArchive + "local/providers/dataground-codex-chatgpt.yaml"
	QualificationPolicyPath    = QualificationArchive + "codex-compatibility/rosetta-runtime-policy.yaml"
	QualificationPolicySHA     = "a1d56c0470c3264c4c37183352d783ebb67911d92ef2eb6ec5f7c76c61f69f39"
	QualificationRuntimeImage  = "quay.io/ai-openshell/sandbox@sha256:df6123b3de3b546e669165facec25e66fd949da08ba458effb90e48746f20362"
	QualificationComposePath   = QualificationTopology + "docker-compose.yml"
	QualificationGatewayPath   = QualificationTopology + "gateway.toml"
	QualificationGatewayToken  = "__RUN_ID__"
	QualificationReportVersion = "dataground.dev.openshell-0112-synthetic-qualification/v2"
)

// Qualification returns the fixed 0.1.12 inputs. These values never select
// the historical evidence profile or a governed worker configuration.
func Qualification() Identity {
	return Identity{
		OpenShellCommit:       "2b9b535669d7348d109ca3193a8114eb30d53435",
		GatewayImage:          "quay.io/ai-openshell/gateway@sha256:c171c95261db6e0d9e245057f21b70896ac9c435d2bc383415914ee72fab3a8c",
		SupervisorImage:       "quay.io/ai-openshell/supervisor@sha256:3750e2cb0dfda4b7985cec1e3975520174483b42561517a6971d838c1f47916f",
		SandboxImage:          SandboxImage,
		ProviderProfileSHA256: "80e0ea5f51b6e33247f3e18f77c1645ab802a92c451ec016add35c794a1061c1",
		RuntimeVersion:        RuntimeVersion,
		GatewayEndpoint:       GatewayEndpoint,
		Driver:                Driver,
		ComposeSHA256:         "35c0857bb4af3b1f144160919f4e4df8abf3065752b37d0c44ed60ff1e4f2f72",
		GatewayConfigSHA256:   "765231bf69a8b053d52b38ceb04a10512fafd4b73fbdd9ba0691562209f3586a",
	}
}
