package canaryprofile

const (
	Release0112               = "0.1.12"
	Release0114               = "0.1.14"
	QualificationPolicySHA    = "a1d56c0470c3264c4c37183352d783ebb67911d92ef2eb6ec5f7c76c61f69f39"
	QualificationGatewayToken = "__RUN_ID__"
)

// QualificationProfile selects archived inputs independently of the local
// release and the accepted credential evidence profile.
type QualificationProfile struct {
	Identity
	Version       string
	ManifestSHA   string
	RuntimeImage  string
	ReportVersion string
	// An empty local scan version permits only the stock workload.
	LocalScanVersion  string
	RequireAllSamples bool
	Tools             *QualificationTools
}

type QualificationTools struct {
	CLI            string `json:"cliSHA256"`
	DockerDriver   string `json:"dockerDriverSHA256"`
	SandboxRuntime string `json:"sandboxRuntimeSHA256"`
}

// A local image can only produce a diagnostic record for a release with a
// separate scan schema. Stock qualification always uses the pinned workload.
func (p QualificationProfile) AllowsWorkload(localImage string) bool {
	return localImage == "" || p.LocalScanVersion != ""
}

func (p QualificationProfile) Manifest() string {
	return "deploy/openshell/credential-evidence/" + p.Version + "-candidate.json"
}

func (p QualificationProfile) Archive() string {
	return "deploy/openshell/credential-evidence/" + p.Version + "-inputs/"
}

func (p QualificationProfile) Topology() string {
	return "deploy/openshell/credential-evidence/" + p.Version + "-qualification/"
}

func Qualification(version string) (QualificationProfile, bool) {
	profile := QualificationProfile{
		Version: version,
		Identity: Identity{
			SandboxImage:          SandboxImage,
			ProviderProfileSHA256: "80e0ea5f51b6e33247f3e18f77c1645ab802a92c451ec016add35c794a1061c1",
			RuntimeVersion:        RuntimeVersion,
			GatewayEndpoint:       GatewayEndpoint,
			Driver:                Driver,
		},
	}
	switch version {
	case Release0112:
		profile.ReportVersion = "dataground.dev.openshell-0112-synthetic-qualification/v2"
		profile.ManifestSHA = "c2217b1aa2d68e527e0c541c65f84b1b89918e3d5a8fa5fdef3c3ac683527bb6"
		profile.OpenShellCommit = "2b9b535669d7348d109ca3193a8114eb30d53435"
		profile.GatewayImage = "quay.io/ai-openshell/gateway@sha256:c171c95261db6e0d9e245057f21b70896ac9c435d2bc383415914ee72fab3a8c"
		profile.SupervisorImage = "quay.io/ai-openshell/supervisor@sha256:3750e2cb0dfda4b7985cec1e3975520174483b42561517a6971d838c1f47916f"
		profile.RuntimeImage = "quay.io/ai-openshell/sandbox@sha256:df6123b3de3b546e669165facec25e66fd949da08ba458effb90e48746f20362"
		profile.ComposeSHA256 = "35c0857bb4af3b1f144160919f4e4df8abf3065752b37d0c44ed60ff1e4f2f72"
		profile.GatewayConfigSHA256 = "765231bf69a8b053d52b38ceb04a10512fafd4b73fbdd9ba0691562209f3586a"
	case Release0114:
		profile.LocalScanVersion = "dataground.dev.openshell-0114-local-scan/v1"
		profile.RequireAllSamples = true
		profile.ReportVersion = "dataground.dev.openshell-0114-synthetic-qualification/v1"
		profile.ManifestSHA = "7ce65f9f9ea393c35bb08a6c3ca76d8f99dd2f6ed2cef068af74f09478401000"
		profile.OpenShellCommit = "7cccb5afd881b06427c0aa0f053f8e429befd348"
		profile.GatewayImage = "quay.io/ai-openshell/gateway@sha256:cfb6297d0d09857f8a1677a9c5bc264f49e0a8ed1c4bf01b0eb671aa74fd00d3"
		profile.SupervisorImage = "quay.io/ai-openshell/supervisor@sha256:bb353738f0204e8ca591e5835f572d639ac842e12b3ef89fe192e882c824490c"
		profile.RuntimeImage = "quay.io/ai-openshell/sandbox@sha256:a8eca740f677d1ca166bb9862a86f903e3f17eb02f83f11c427c78d9e4f9200d"
		profile.ComposeSHA256 = "b48ef96bb2b099fdbd3a6bc9d8366be602acc4d4f0185df5162967de29261654"
		profile.GatewayConfigSHA256 = "d4b68c57a7e525fe90a03918377c41e486e8a9d99ae9ea8c2b3c0deed6bbb296"
		profile.Tools = &QualificationTools{
			CLI:            "e8f0b6ad0b4fce6d484ef7b9e9e731d41c2618168ea4a24f9599eea6a32f9d73",
			DockerDriver:   "85e2cf8816ab508a3069326bab5f161d7686426e9908a05824485170d5304d86",
			SandboxRuntime: "a44a2b63388450e544ac3e9bb261fb4d4aec3250e6570d789a4fb5724dd10516",
		}
	default:
		return QualificationProfile{}, false
	}
	return profile, true
}
