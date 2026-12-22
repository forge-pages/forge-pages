package apitypes

// API endpoints without parameters. openapi/forge-pages.yaml describes all of them, and clients build
// their requests with libs/wire.
const (
	ServerPath      = "/api/v1/server"      // GET: ServerInfo
	ForgesPath      = "/api/v1/forges"      // GET: []Forge
	LoginStartPath  = "/api/v1/auth/device" // POST LoginStartRequest: LoginStart
	LoginPollPath   = "/api/v1/auth/poll"   // POST LoginPollRequest: LoginPoll
	MePath          = "/api/v1/me"          // GET: Me
	DeploymentsPath = "/api/v1/deployments" // POST multipart (meta: DeployRequest, archive): DeployResult
	// ProjectsPath is the project collection endpoint. GET: Page[Project]; POST ProjectCreateRequest:
	// ProjectWriteResult (registers a project before its first upload).
	ProjectsPath = "/api/v1/projects"
	// NamespacesPath is the namespace collection endpoint: GET lists (Page[Namespace]), POST
	// (NamespaceEnableRequest) enables or joins (Namespace).
	NamespacesPath = "/api/v1/namespaces"
	InvitesPath    = "/api/v1/invites"   // GET: Page[Invite]; POST InviteCreateRequest: Invite (with Code)
	UsersPath      = "/api/v1/users"     // GET: Page[User]
	TLSPath        = "/api/v1/tls"       // GET: Page[TLSStatus] (admins)
	TLSRetryPath   = "/api/v1/tls/retry" // POST TLSRetryRequest: TLSStatus (admins)
)

// CurrentRepoProject stands for "the repository of this CI identity or project token" in
// the preview endpoints, for CI jobs that don't know their project's name.
const CurrentRepoProject = "_"
