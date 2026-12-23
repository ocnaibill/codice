package main

import (
	"database/sql"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"time"

	"github.com/go-chi/chi/v5"
	chiMiddleware "github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"
	"github.com/go-chi/httprate"
	"github.com/ocnaibill/codice/backend/internal/backup"
	"github.com/ocnaibill/codice/backend/internal/handlers"
	"github.com/ocnaibill/codice/backend/internal/ldapauth"
	"github.com/ocnaibill/codice/backend/internal/logins"
	appMiddleware "github.com/ocnaibill/codice/backend/internal/middleware"
	"github.com/ocnaibill/codice/backend/internal/sessions"
	"github.com/ocnaibill/codice/backend/internal/storage"
	"github.com/ocnaibill/codice/backend/internal/updates"
	"github.com/redis/go-redis/v9"
)

type routerDeps struct {
	DB          *sql.DB
	RedisClient *redis.Client
	Sessions    *sessions.Store
	Auth        appMiddleware.Authenticator
	WS          *handlers.WsHandler
	StoragePath string
	Mover       *storage.Mover
	// TrustedProxies are the reverse proxies whose X-Forwarded-For is believed when
	// telling clients apart for rate limits (CODICE_TRUSTED_PROXIES).
	TrustedProxies []netip.Prefix
	// PublicURL is CODICE_PUBLIC_URL, already checked, or empty.
	PublicURL string
	// Version and SourceURL are what the "Sobre" screen shows (see internal/version).
	Version, SourceURL string
	// Logins is the record of sign-ins; nil records nothing.
	Logins *logins.Recorder
	// DataExport is "Exportar meus dados".
	DataExport *handlers.DataExportHandler
	// BackupPanel is what the owner's backup buttons run; the zero value is "not set up".
	BackupPanel backup.Panel
	// Updates knows the new versions and asks the updater for one (DEC-204).
	Updates *updates.Service
	// Directory is the LDAP directory, nil when it is not configured.
	Directory     ldapauth.Directory
	DirectoryHost string
	DirectoryBase string
	// CatalogGate limits how many heavy reads of the catalog (the list, the counters, the search, the favorites) run at once;
	// nil is no limit. See appMiddleware.Gate.
	CatalogGate func(http.Handler) http.Handler
	// Performance is the owner's tuning (the "Desempenho" part of the System tab).
	Performance *handlers.PerformanceHandler
	// Optional overrides, so route tests can run without a database.
	FileLookup  handlers.FileLookup
	CoverLookup handlers.FileLookup
	// SecretKey is the master key of the deployment (CODICE_SECRET_KEY), which seals the key of the wiki provider (DEC-185).
	SecretKey string
}

// newRouter wires every HTTP route. Keeping it separate from main lets tests
// check authorization on the real route table without a database.
func newRouter(d routerDeps) http.Handler {
	db := d.DB

	libHandler := &handlers.LibraryHandler{DB: db, Trash: &storage.Trash{DB: db, Root: d.StoragePath}}
	uploadHandler := &handlers.UploadHandler{DB: db, RedisClient: d.RedisClient}
	healthHandler := &handlers.HealthHandler{DB: db, Redis: d.RedisClient}
	sessionsHandler := &handlers.SessionsHandler{DB: db, Sessions: d.Sessions}
	authHandler := &handlers.AuthHandler{DB: db, Sessions: d.Sessions, Directory: d.Directory, Logins: d.Logins}
	loginsAdmin := &handlers.LoginsAdminHandler{DB: db, Logins: d.Logins}
	dataExport := d.DataExport
	backupAdmin := &handlers.BackupAdminHandler{DB: db, StoragePath: d.StoragePath, Panel: d.BackupPanel}
	ldapAdmin := &handlers.LDAPAdminHandler{DB: db, Directory: d.Directory, Host: d.DirectoryHost, BaseDN: d.DirectoryBase}
	appTokensHandler := &handlers.AppTokensHandler{Sessions: d.Sessions}
	invitesHandler := &handlers.InvitationsHandler{DB: db, Sessions: d.Sessions, Logins: d.Logins}
	resetsHandler := &handlers.PasswordResetsHandler{DB: db, Disconnect: d.WS.DisconnectUser}
	ownershipHandler := &handlers.OwnershipHandler{DB: db}
	usersHandler := &handlers.UsersHandler{DB: db, Disconnect: d.WS.DisconnectUser}
	jobsHandler := &handlers.JobsHandler{DB: db, RedisClient: d.RedisClient, StoragePath: d.StoragePath}
	dupesHandler := &handlers.DuplicatesHandler{DB: db}
	versionsHandler := &handlers.VersionsHandler{DB: db}
	peopleHandler := &handlers.PeopleHandler{DB: db, CoversDir: filepath.Join(d.StoragePath, "covers"), RedisClient: d.RedisClient}
	providersHandler := &handlers.ProvidersHandler{DB: db, RedisClient: d.RedisClient}
	trashHandler := &handlers.TrashHandler{Trash: &storage.Trash{DB: db, Root: d.StoragePath}}
	storageHandler := &handlers.StorageHandler{Mover: d.Mover, DB: db, StoragePath: d.StoragePath}
	favoritesHandler := &handlers.FavoritesHandler{DB: db}
	collectionsHandler := &handlers.CollectionsHandler{DB: db}
	collectionsAdmin := &handlers.CollectionsAdminHandler{DB: db}
	collectionImages := &handlers.CollectionImagesHandler{DB: db, CoversDir: filepath.Join(d.StoragePath, "covers")}
	personalCollections := &handlers.PersonalCollectionsHandler{DB: db}
	workTitles := &handlers.WorkTitlesHandler{DB: db}
	workCover := &handlers.WorkCoverHandler{DB: db, CoversDir: filepath.Join(d.StoragePath, "covers"),
		SearchDir: filepath.Join(d.StoragePath, "cache", "cover-search"), RedisClient: d.RedisClient}
	categories := &handlers.CategoriesHandler{DB: db}
	categoryRules := &handlers.CategoryRulesHandler{DB: db}
	workContributors := &handlers.WorkContributorsHandler{DB: db}
	progressHandler := &handlers.ProgressHandler{DB: db}
	searchHandler := &handlers.SearchHandler{DB: db}
	equivalenceHandler := &handlers.EquivalenceHandler{DB: db}
	outlineHandler := &handlers.OutlineHandler{DB: db}
	previewHandler := &handlers.PreviewHandler{DB: db}
	ratingsHandler := &handlers.RatingsHandler{DB: db}
	embeddingsAdmin := &handlers.EmbeddingsAdminHandler{DB: db}
	modelsAdmin := &handlers.ModelsAdminHandler{DB: db}
	servicesAdmin := &handlers.ServicesHandler{DB: db, Redis: d.RedisClient}
	dictionaryAdmin := &handlers.DictionaryAdminHandler{DB: db, RedisClient: d.RedisClient}
	dictionaryLookup := &handlers.DictionaryLookupHandler{DB: db}
	ocrAdmin := &handlers.OCRHandler{DB: db}
	ocrSettings := &handlers.OCRSettingsHandler{DB: db}
	notesHandler := &handlers.NotesHandler{DB: db}
	graphHandler := &handlers.GraphHandler{DB: db}
	wikiHandler := &handlers.WikiHandler{DB: db}
	wikiAdmin := &handlers.WikiAdminHandler{DB: db, RedisClient: d.RedisClient, SecretKey: d.SecretKey}
	statsHandler := &handlers.StatsHandler{DB: db}

	r := chi.NewRouter()
	r.Use(chiMiddleware.Logger)
	r.Use(chiMiddleware.Recoverer)
	r.Use(appMiddleware.WithClientIP(d.TrustedProxies))
	r.Use(appMiddleware.LimitBody(appMiddleware.MaxJSONBody))

	// PERF-03: Gzip compression middleware
	r.Use(chiMiddleware.Compress(5, "text/html", "text/css", "text/javascript", "application/json", "application/javascript", "image/svg+xml"))

	allowedOrigin := os.Getenv("CORS_ALLOWED_ORIGINS")
	if allowedOrigin == "" {
		allowedOrigin = "http://localhost:5173"
	}

	r.Use(cors.Handler(cors.Options{
		AllowedOrigins: []string{allowedOrigin},
		AllowedMethods: []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
		AllowedHeaders: []string{"Accept", "Authorization", "Content-Type", "X-CSRF-Token"},
	}))

	r.Get("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("📚 Códice API is online!"))
	})

	// Rate limiting for auth endpoints (SEC-09): 10 requests per minute per IP
	authRateLimit := authRateLimiter(d.TrustedProxies, d.Logins)

	// Public Auth & Setup Endpoints
	// Public, and answers only ok/down per component: for containers and load balancers.
	r.Get("/healthz", healthHandler.Get)

	// A question the app asks at every load, and that tells nothing a person could use to guess a password: it has a limit of
	// its own, so that reloading the page never uses up the attempts of the sign-in.
	r.With(statusRateLimiter(d.TrustedProxies)).Get("/auth/setup-status", authHandler.GetSetupStatus)
	r.With(authRateLimit).Post("/auth/setup", authHandler.SetupMasterAdmin)
	r.With(authRateLimit).Post("/auth/register", authHandler.Register)
	r.With(authRateLimit).Post("/auth/login", authHandler.Login)
	r.With(authRateLimit).Post("/auth/link", authHandler.Link)
	// Invitations are the way in while public registration is off (DEC-050).
	r.With(authRateLimit).Get("/auth/invitation", invitesHandler.Check)
	r.With(authRateLimit).Post("/auth/redeem", invitesHandler.Redeem)
	// Forgotten password without e-mail (DEC-063): ask, get approved, use the link.
	r.With(authRateLimit).Post("/auth/reset-request", resetsHandler.Request)
	r.With(authRateLimit).Get("/auth/reset", resetsHandler.Check)
	r.With(authRateLimit).Post("/auth/reset", resetsHandler.Redeem)

	// Session-backed authentication: a bearer token is only good while its
	// session row is live and the account is not blocked.
	auth := d.Auth.Middleware
	assets := d.Auth.Assets // also accepts a short-lived ?rt= token, GET/HEAD only
	// Catalog administration: owner and admin only (DEC-003, RF-007).
	staff := func(next http.Handler) http.Handler {
		return auth(appMiddleware.RequireStaff(next))
	}
	// The same, for what a picture on the page loads without headers (the covers a search found): the short-lived asset token is enough to
	// read, and the account behind it must still be staff.
	staffAssets := func(next http.Handler) http.Handler {
		return assets(appMiddleware.RequireStaff(next))
	}
	// Instance-level actions: owner only (DEC-056).
	owner := func(next http.Handler) http.Handler {
		return auth(appMiddleware.RequireOwner(next))
	}

	// The heavy reads of the catalog go through the gate before the authentication, which reads the database itself.
	catalog := d.CatalogGate
	if catalog == nil {
		catalog = func(next http.Handler) http.Handler { return next }
	}

	// Protected Application Endpoints (any authenticated user)
	r.With(catalog, auth).Get("/works", libHandler.GetWorks)
	r.With(catalog, auth).Get("/collections", collectionsHandler.List)
	r.With(catalog, auth).Get("/collections/{id}", collectionsHandler.Get)
	r.With(staff).Post("/collections", collectionsAdmin.Create)
	r.With(staff).Patch("/collections/{id}", collectionsAdmin.Rename)
	r.With(staff).Delete("/collections/{id}", collectionsAdmin.Retire)
	r.With(staff).Post("/collections/{id}/restore", collectionsAdmin.Restore)
	r.With(staff).Put("/collections/{id}/works/{workId}", collectionsAdmin.AddWork)
	r.With(staff).Delete("/collections/{id}/works/{workId}", collectionsAdmin.RemoveWork)
	r.With(staff).Put("/collections/{id}/order", collectionsAdmin.Order)
	r.With(staff).Put("/collections/{id}/cover", collectionImages.SetCover)
	r.With(staff).Delete("/collections/{id}/cover", collectionImages.ResetCover)
	r.With(staff).Put("/collections/{id}/banner", collectionImages.SetBanner)
	r.With(staff).Delete("/collections/{id}/banner", collectionImages.ResetBanner)
	r.With(staff).Put("/collections/{id}/classification", collectionsAdmin.Classify)
	r.With(staff).Put("/collections/{id}/grouping", collectionsAdmin.Group)
	r.With(staff).Post("/collections/{id}/share", collectionsAdmin.Share)
	// The lists of a person: anyone signed in keeps their own (RN-006), and nobody reaches another person's.
	r.With(auth).Post("/my/collections", personalCollections.Create)
	r.With(auth).Patch("/my/collections/{id}", personalCollections.Rename)
	r.With(auth).Delete("/my/collections/{id}", personalCollections.Retire)
	r.With(auth).Post("/my/collections/{id}/restore", personalCollections.Restore)
	r.With(auth).Put("/my/collections/{id}/works/{workId}", personalCollections.AddWork)
	r.With(auth).Delete("/my/collections/{id}/entries/{entryId}", personalCollections.RemoveEntry)
	r.With(auth).Put("/my/collections/{id}/order", personalCollections.Order)
	r.With(auth).Put("/works/{id}/rating", ratingsHandler.Put)
	r.With(auth).Delete("/works/{id}/rating", ratingsHandler.Delete)
	r.With(auth).Put("/works/{id}/read-later", personalCollections.AddReadLater)
	r.With(auth).Delete("/works/{id}/read-later", personalCollections.RemoveReadLater)
	r.With(auth).Get("/works/{id}", libHandler.GetWorkByID)
	r.With(auth).Get("/works/{id}/series", collectionsHandler.WorkSeries)
	r.With(catalog, auth).Get("/search", searchHandler.Search)
	r.With(auth).Patch("/works/{id}/progress", libHandler.UpdateProgress)
	r.With(auth).Get("/progress/files/{id}", progressHandler.Get)
	r.With(auth).Get("/progress/files/{id}/compare", progressHandler.Compare)
	r.With(auth).Put("/progress/files/{id}", progressHandler.Put)
	r.With(auth).Put("/progress/files/{id}/completion", progressHandler.SetCompletion)
	r.With(auth).Post("/progress/files/{id}/opened", progressHandler.Opened)
	r.With(auth).Put("/progress/works/{id}/finished", progressHandler.SetWorkFinished)
	r.With(auth).Get("/progress/files/{id}/equivalent", equivalenceHandler.Find)
	r.With(auth).Get("/progress/files/{id}/outline", outlineHandler.Get)
	r.With(auth).Get("/progress/files/{id}/preview", previewHandler.Get)
	r.With(auth).Post("/progress/files/{id}/equivalent/accept", equivalenceHandler.Accept)
	r.With(auth).Post("/works/{id}/reading-heartbeat", libHandler.ReadingHeartbeat)

	// Catalog administration
	r.With(staff).Put("/works/{id}", libHandler.UpdateWork)
	r.With(staff).Post("/works/{id}/titles", workTitles.Add)
	r.With(staff).Put("/works/{id}/cover", workCover.Set)
	r.With(staff).Delete("/works/{id}/cover", workCover.Reset)
	r.With(staff).Post("/works/{id}/cover/search", workCover.RequestSearch)
	r.With(staff).Get("/works/{id}/cover/search", workCover.SearchResult)
	r.With(staffAssets).Get("/works/{id}/cover/candidates/{file}", workCover.Candidate)
	r.With(staff).Put("/works/{id}/categories", categories.SetForWork)
	r.With(auth).Get("/categories", categories.List)
	r.With(staff).Post("/admin/categories", categories.Create)
	r.With(staff).Put("/admin/categories/{id}", categories.Update)
	r.With(staff).Delete("/admin/categories/{id}", categories.Delete)
	r.With(staff).Get("/admin/categories/rules", categoryRules.List)
	r.With(staff).Post("/admin/categories/{id}/rules", categoryRules.Add)
	r.With(staff).Delete("/admin/categories/rules/{ruleId}", categoryRules.Remove)
	r.With(staff).Get("/admin/categories/rules/preview", categoryRules.Preview)
	r.With(staff).Post("/admin/categories/rules/apply", categoryRules.Apply)
	r.With(staff).Get("/admin/categories/starter", categoryRules.StarterList)
	r.With(staff).Post("/admin/categories/starter", categoryRules.CreateFromStarter)
	r.With(staff).Delete("/works/{id}/titles/{titleId}", workTitles.Remove)
	r.With(staff).Patch("/works/{id}/editions/{editionId}", workTitles.EditEdition)
	r.With(staff).Post("/works/{id}/contributors", workContributors.Add)
	r.With(staff).Put("/works/{id}/contributors/order", workContributors.Order)
	r.With(staff).Delete("/works/{id}/contributors/{personId}/{role}", workContributors.Remove)
	r.With(staff).Delete("/works/{id}", libHandler.DeleteWork)
	r.With(staff).Post("/works/{id}/restore", libHandler.RestoreWork)
	r.With(staff).Get("/admin/suggestions", libHandler.SuggestionQueue)
	r.With(staff).Get("/works/{id}/candidates", libHandler.ListCandidates)
	r.With(staff).Post("/works/{id}/candidates/{candidateID}/accept", libHandler.AcceptCandidate)
	r.With(staff).Post("/works/{id}/candidates/{candidateID}/reject", libHandler.RejectCandidate)
	r.With(staff).Post("/upload", uploadHandler.HandleUpload)
	r.With(staff).Post("/works/bulk-import", uploadHandler.HandleBulkImport)

	// Session, resource tokens and app tokens
	r.With(auth).Get("/about", (&handlers.AboutHandler{Version: d.Version, SourceURL: d.SourceURL}).Get)
	r.With(auth).Get("/auth/logins", loginsAdmin.Own)
	r.With(auth).Get("/auth/export", dataExport.Latest)
	r.With(auth).Post("/auth/export", dataExport.Request)
	r.With(auth).Get("/auth/export/{id}/download", dataExport.Download)
	r.With(auth).Delete("/auth/export/{id}", dataExport.Delete)
	r.With(auth).Get("/auth/sessions", sessionsHandler.List)
	r.With(auth).Post("/auth/sessions/revoke-others", sessionsHandler.RevokeOthers)
	r.With(auth).Delete("/auth/sessions/{id}", sessionsHandler.Revoke)
	r.With(auth).Get("/auth/me", authHandler.Me)
	r.With(auth, authRateLimit).Post("/auth/password", authHandler.ChangePassword)
	r.With(auth).Post("/auth/notices/{id}/ack", handlers.AckNotice(db))

	// Ownership changes hands in two steps (RF-038). Recovery when the owner is
	// unavailable is not a route: it is a command run on the server (DEC-057).
	r.With(auth).Get("/ownership/transfer", ownershipHandler.Get)
	r.With(owner, authRateLimit).Post("/ownership/transfer", ownershipHandler.Start)
	r.With(owner).Delete("/ownership/transfer", ownershipHandler.Cancel)
	r.With(auth, authRateLimit).Post("/ownership/transfer/accept", ownershipHandler.Accept)
	r.With(auth).Post("/ownership/transfer/decline", ownershipHandler.Decline)
	r.With(auth).Post("/auth/logout", authHandler.Logout)
	r.With(auth).Post("/auth/resource-token", authHandler.ResourceToken)
	r.With(auth).Post("/auth/app-tokens", appTokensHandler.Create)
	r.With(auth).Get("/auth/app-tokens", appTokensHandler.List)
	r.With(auth).Delete("/auth/app-tokens/{id}", appTokensHandler.Revoke)

	// Jobs administration (RF-020)
	r.With(staff).Get("/admin/jobs", jobsHandler.List)
	r.With(staff).Post("/admin/jobs/rerun-failed", jobsHandler.RerunFailed)
	r.With(staff).Post("/admin/jobs/{id}/rerun", jobsHandler.Rerun)
	r.With(staff).Post("/admin/jobs/{id}/cancel", jobsHandler.Cancel)
	r.With(staff).Post("/admin/works/{id}/extract-text", jobsHandler.ExtractText)
	r.With(staff).Post("/admin/works/{id}/metadata-refresh", jobsHandler.RefreshMetadata)
	r.With(staff).Get("/admin/works/{id}/metadata-refresh", jobsHandler.MetadataRefreshStatus)

	// Storage administration (RF-044): preview, then confirm that exact preview
	r.With(staff).Get("/admin/storage/reorganize", storageHandler.PreviewReorganize)
	r.With(staff).Post("/admin/storage/reorganize", storageHandler.Reorganize)

	// Referenced library: only the owner authorises directories (DEC-035); owner
	// and admin catalogue inside them.
	r.With(staff).Get("/admin/storage/roots", storageHandler.ListRoots)
	r.With(owner).Post("/admin/storage/roots", storageHandler.AddRoot)
	r.With(owner).Delete("/admin/storage/roots/{id}", storageHandler.RemoveRoot)
	r.With(staff).Post("/admin/storage/roots/{id}/purge-retired", storageHandler.PurgeRetired)
	r.With(staff).Get("/admin/storage/referenced", storageHandler.ListReferenced)
	r.With(staff).Get("/admin/storage/transfers", storageHandler.Transfers)
	r.With(staff).Post("/admin/library/scan", storageHandler.Scan)
	r.With(staff).Post("/admin/library/move-to-managed", storageHandler.MoveToManaged)
	r.With(staff).Get("/admin/storage/cleanups", storageHandler.ListCleanups)
	r.With(staff).Post("/admin/storage/cleanups/retry", storageHandler.RetryCleanups)

	// Trash (RF-045): staff can look, restore and empty; only the owner sets the
	// automatic cleanup. Anything that destroys bytes asks for confirm=true.
	r.With(staff).Get("/admin/retired-works", trashHandler.RetiredWorks)
	r.With(staff).Get("/admin/trash", trashHandler.List)
	r.With(staff).Post("/admin/trash/{id}/restore", trashHandler.Restore)
	r.With(staff).Delete("/admin/trash/{id}", trashHandler.Delete)
	r.With(staff).Post("/admin/trash/empty", trashHandler.Empty)
	r.With(staff).Get("/admin/trash/policy", trashHandler.GetPolicy)
	r.With(owner).Put("/admin/trash/policy", trashHandler.SetPolicy)
	r.With(owner).Get("/admin/trash/policy/preview", trashHandler.PreviewPolicy)
	r.With(owner).Post("/admin/trash/policy/apply", trashHandler.ApplyPolicy)
	r.With(staff).Get("/admin/logins", loginsAdmin.List)
	r.With(owner).Put("/admin/logins/settings", loginsAdmin.SetRetention)
	updatesAdmin := &handlers.UpdatesHandler{Updates: d.Updates}
	r.With(staff).Get("/admin/updates", updatesAdmin.Get)
	r.With(owner, authRateLimit).Post("/admin/updates/check", updatesAdmin.Check)
	r.With(owner).Put("/admin/updates/settings", updatesAdmin.Configure)
	r.With(owner, authRateLimit).Post("/admin/updates/run", updatesAdmin.Run)
	r.With(staff).Get("/admin/backup", backupAdmin.Get)
	// The owner makes and checks a package from the panel (DEC-123): the password is asked again, so the
	// attempts have the limit of the sign-in. Restoring and downloading stay with codice-admin.
	r.With(owner, authRateLimit).Post("/admin/backup/run", backupAdmin.Run)
	r.With(owner, authRateLimit).Post("/admin/backup/verify", backupAdmin.Verify)
	r.With(staff).Get("/admin/storage/orphans", trashHandler.Orphans)
	r.With(staff).Post("/admin/storage/orphans/trash", trashHandler.TrashOrphans)

	// Possible duplicates (DEC-029): the system proposes, an admin decides.
	r.With(staff).Get("/admin/duplicates", dupesHandler.List)
	r.With(staff).Post("/admin/duplicates/scan", dupesHandler.Scan)
	r.With(staff).Post("/admin/duplicates/{id}/dismiss", dupesHandler.Dismiss)
	r.With(staff).Post("/admin/duplicates/{id}/link", dupesHandler.Link)
	// Putting the files of one book under one work by hand, and taking them out again (#37).
	r.With(staff).Post("/admin/works/{id}/join", versionsHandler.Join)
	r.With(staff).Post("/admin/works/{id}/not-same-as", versionsHandler.NotTheSame)
	r.With(staff).Post("/admin/editions/{id}/split", versionsHandler.Split)
	// People who may be the same person: the system proposes, an admin decides (#36).
	r.With(staff).Get("/admin/people/merges", peopleHandler.List)
	r.With(staff).Post("/admin/people/merges/{id}/merge", peopleHandler.Merge)
	r.With(staff).Post("/admin/people/merges/{id}/dismiss", peopleHandler.Dismiss)
	r.With(staff).Get("/admin/people/names", peopleHandler.Names)
	r.With(staff).Put("/admin/people/{id}/name", peopleHandler.SetName)
	r.With(staff).Put("/admin/people/{id}/profile", peopleHandler.SetProfile)
	r.With(staff).Delete("/admin/people/{id}/profile", peopleHandler.ResetProfile)
	r.With(staff).Post("/admin/people/{id}/profile/photo", peopleHandler.SetPhoto)
	r.With(staff).Post("/admin/people/{id}/profile/search", peopleHandler.RequestSearch)
	r.With(staff).Get("/admin/people/{id}/profile/search", peopleHandler.SearchResult)
	r.With(staff).Post("/admin/people/{id}/profile/link", peopleHandler.LinkProfile)
	// How names are shown (#64): each account chooses, the owner sets the library's default.
	r.With(catalog, auth).Get("/people/{id}", peopleHandler.Page)
	r.With(auth).Get("/auth/preferences", peopleHandler.GetPreferences)
	r.With(auth).Put("/auth/preferences", peopleHandler.SetPreferences)
	r.With(owner).Put("/admin/name-order", peopleHandler.SetLibraryOrder)
	r.With(staff).Get("/admin/metadata-providers", providersHandler.List)
	r.With(owner).Put("/admin/metadata-providers/{id}", providersHandler.Set)
	r.With(owner).Post("/admin/metadata-providers/{id}/test", providersHandler.Test)

	// Accounts: owner and admins list and block (the policy decides who may act on
	// whom); only the owner changes roles.
	r.With(staff).Get("/users", usersHandler.List)
	r.With(staff).Get("/users/{id}/sessions", sessionsHandler.ListFor)
	r.With(staff).Delete("/users/{id}/sessions", sessionsHandler.RevokeAllFor)
	r.With(staff).Delete("/users/{id}/sessions/{sid}", sessionsHandler.RevokeFor)
	r.With(staff).Post("/users/{id}/block", usersHandler.Block)
	r.With(staff).Post("/users/{id}/unblock", usersHandler.Unblock)
	r.With(staff).Delete("/users/{id}", usersHandler.Delete)
	r.With(owner).Put("/users/{id}/role", usersHandler.UpdateRole)
	r.With(owner).Get("/admin/ldap", ldapAdmin.Get)
	r.With(owner).Put("/admin/ldap/policy", ldapAdmin.SetPolicy)
	r.With(owner).Post("/admin/ldap/check", ldapAdmin.Check)
	// Dictionaries (#109, DEC-115): third-party data. The staff sees which there are; only the owner installs, cancels or
	// removes one (installing makes the server download it).
	// Whoever reads can look a word up (what was installed is the owner's choice).
	r.With(auth).Get("/dictionary", dictionaryLookup.Lookup)
	r.With(auth).Get("/dictionary/languages", dictionaryLookup.Languages)
	r.With(auth).Get("/dictionary/others", dictionaryLookup.Others)
	r.With(staff).Get("/admin/dictionaries", dictionaryAdmin.List)
	r.With(owner).Post("/admin/dictionaries/{id}/install", dictionaryAdmin.Install)
	r.With(owner).Post("/admin/dictionaries/{id}/cancel", dictionaryAdmin.Cancel)
	r.With(owner).Delete("/admin/dictionaries/{id}", dictionaryAdmin.Remove)
	r.With(owner).Get("/admin/embeddings", embeddingsAdmin.Get)
	r.With(owner).Get("/admin/models", modelsAdmin.Get)
	r.With(owner).Put("/admin/models/comic-ocr", modelsAdmin.SetComicOCR)
	r.With(owner).Post("/admin/models/comic-ocr/reread", modelsAdmin.RereadComicOCR)
	r.With(staff).Get("/admin/services", servicesAdmin.Get)
	r.With(owner).Put("/admin/embeddings", embeddingsAdmin.Set)
	r.With(staff).Get("/admin/ocr", ocrAdmin.List)
	r.With(staff).Post("/admin/works/{id}/ocr/retry", ocrAdmin.Retry)
	r.With(staff).Post("/admin/files/{fileId}/ocr/language", ocrAdmin.SetLanguage)
	r.With(owner).Get("/admin/ocr/settings", ocrSettings.Get)
	r.With(owner).Put("/admin/ocr/settings", ocrSettings.Set)
	performanceHandler := d.Performance
	if performanceHandler == nil {
		performanceHandler = &handlers.PerformanceHandler{DB: db}
	}
	r.With(staff).Get("/admin/performance", performanceHandler.Get)
	r.With(owner).Put("/admin/performance", performanceHandler.Set)
	r.With(staff).Get("/invitations", invitesHandler.List)
	r.With(staff).Post("/invitations", invitesHandler.Create)
	r.With(staff).Delete("/invitations/{id}", invitesHandler.Revoke)
	r.With(staff).Get("/password-resets", resetsHandler.List)
	r.With(staff).Post("/password-resets/{id}/approve", resetsHandler.Approve)
	r.With(staff).Post("/password-resets/{id}/reject", resetsHandler.Reject)

	// Favorites, notes/quotes, and dashboard stats
	r.With(auth).Post("/works/{id}/favorite", favoritesHandler.AddFavorite)
	r.With(auth).Delete("/works/{id}/favorite", favoritesHandler.RemoveFavorite)
	r.With(catalog, auth).Get("/favorites", favoritesHandler.GetFavorites)
	r.With(auth).Post("/collections/{id}/favorite", favoritesHandler.AddCollectionFavorite)
	r.With(auth).Delete("/collections/{id}/favorite", favoritesHandler.RemoveCollectionFavorite)
	r.With(auth).Post("/works/{id}/notes", notesHandler.CreateNote)
	r.With(auth).Get("/notes", notesHandler.ListNotes)
	r.With(auth).Get("/notes/facets", notesHandler.NoteFacets)
	r.With(auth).Get("/notes/export", notesHandler.ExportNotes)
	// What a person marked on a reading device (a Kindle's My Clippings.txt, KOReader's export of highlights) comes in as notes.
	notesImport := &handlers.NotesImportHandler{DB: db, StorageRoot: d.StoragePath}
	r.With(auth).Post("/notes/import/preview", notesImport.Preview)
	r.With(auth).Post("/notes/import", notesImport.Import)

	// Sending a book to the e-reader by e-mail (DEC-059: the server of the house is the owner's to give, and off until then).
	mailAdmin := &handlers.MailAdminHandler{DB: db, SecretKey: d.SecretKey}
	kindle := &handlers.KindleHandler{DB: db, StorageRoot: d.StoragePath, SecretKey: d.SecretKey}
	r.With(owner).Get("/admin/mail", mailAdmin.Get)
	r.With(owner).Put("/admin/mail", mailAdmin.Put)
	r.With(owner).Post("/admin/mail/test", mailAdmin.Test)
	r.With(auth).Get("/auth/kindle", kindle.Get)
	r.With(auth).Put("/auth/kindle", kindle.Put)
	r.With(auth).Post("/works/{id}/send-to-kindle", kindle.Send)
	r.With(auth).Patch("/notes/{id}", notesHandler.UpdateNote)
	r.With(auth).Delete("/notes/{id}", notesHandler.DeleteNote)

	// The manual graph: a person's concepts and the relations they draw (DEC-109). All personal.
	// The automatic wiki (DEC-177 to DEC-183): everyone reads it up to their own point of reading (cut on the server, DEC-179);
	// owner and admins import and remove it (DEC-180).
	r.With(auth).Get("/works/{id}/wiki", wikiHandler.ForWork)
	r.With(auth).Get("/wiki/{id}/entities/{slug}", wikiHandler.Entity)
	r.With(auth).Get("/wiki/{id}/graph", wikiHandler.Graph)
	// What the staff does with a wiki that was updated or has a wrong sentence (DEC-180, RF-052).
	r.With(staff).Get("/wiki/{id}/review", wikiHandler.Review)
	r.With(staff).Post("/wiki/{id}/review/approve", wikiHandler.Approve)
	r.With(staff).Post("/wiki/{id}/review/undo", wikiHandler.UndoChange)
	r.With(staff).Put("/wiki/{id}/sentences/{sid}/hidden", wikiHandler.SetSentenceHidden)
	r.With(staff).Post("/wiki/{id}/manual", wikiHandler.CreateManual)
	r.With(staff).Get("/wiki/{id}/manual", wikiHandler.ListManual)
	r.With(staff).Put("/wiki/{id}/manual/{item}", wikiHandler.UpdateManual)
	r.With(staff).Delete("/wiki/{id}/manual/{item}", wikiHandler.DeleteManual)
	r.With(staff).Post("/wiki/{id}/identity", wikiHandler.Identity)
	r.With(staff).Get("/wiki/{id}/identity", wikiHandler.IdentityRules)
	r.With(staff).Delete("/wiki/{id}/identity/{rule}", wikiHandler.ForgetIdentityRule)
	r.With(staff).Post("/admin/wiki/import", wikiHandler.Import)
	r.With(staff).Delete("/admin/wiki/{id}", wikiHandler.Delete)
	// Its tab in the administration (DEC-185): the provider is the owner's (DEC-177), the queue and the works are owner's and admins'.
	r.With(staff).Get("/admin/wiki-provider", wikiAdmin.Provider)
	r.With(owner).Put("/admin/wiki-provider", wikiAdmin.SetProvider)
	r.With(owner).Delete("/admin/wiki-provider", wikiAdmin.DeleteProvider)
	r.With(owner).Post("/admin/wiki-provider/test", wikiAdmin.TestProvider)
	r.With(staff).Get("/admin/wiki-settings", wikiAdmin.Settings)
	r.With(owner).Put("/admin/wiki-settings", wikiAdmin.SetSettings)
	r.With(staff).Get("/admin/wiki-runs", wikiAdmin.Runs)
	r.With(staff).Post("/admin/wiki-runs", wikiAdmin.Generate)
	r.With(staff).Post("/admin/wiki-runs/all", wikiAdmin.GenerateAll)
	r.With(staff).Post("/admin/wiki-runs/{id}/{action:pause|resume|cancel}", wikiAdmin.ControlRun)
	r.With(staff).Get("/admin/wiki-library", wikiAdmin.Library)
	r.With(staff).Put("/admin/wiki-exclusions", wikiAdmin.SetExcluded)

	r.With(auth).Get("/graph/types", graphHandler.Types)
	r.With(auth).Get("/concepts", graphHandler.ListConcepts)
	r.With(auth).Post("/concepts", graphHandler.CreateConcept)
	r.With(auth).Get("/concepts/resolve", graphHandler.ResolveConcept)
	r.With(auth).Get("/concepts/{id}", graphHandler.GetConcept)
	r.With(auth).Patch("/concepts/{id}", graphHandler.UpdateConcept)
	r.With(auth).Delete("/concepts/{id}", graphHandler.DeleteConcept)
	r.With(auth).Get("/relations", graphHandler.ListRelations)
	r.With(auth).Post("/relations", graphHandler.CreateRelation)
	r.With(auth).Patch("/relations/{id}", graphHandler.UpdateRelation)
	r.With(auth).Delete("/relations/{id}", graphHandler.DeleteRelation)
	r.With(catalog, auth).Get("/stats", statsHandler.GetStats)

	// Page streaming endpoints (CBZ/CBR)
	pageHandler := &handlers.PageHandler{DB: db}
	r.With(assets).Get("/works/{id}/pages", pageHandler.GetPages)
	r.With(assets).Get("/works/{id}/pages/{page}", pageHandler.ServePage)
	r.With(assets).Get("/works/{id}/pages/{page}/thumbnail", pageHandler.ServePageThumbnail)

	// Text file serving (TXT, MD)
	mediaHandler := &handlers.MediaHandler{DB: db}
	r.With(assets).Get("/works/{id}/text", mediaHandler.ServeText)
	r.With(assets).Get("/works/{id}/audio", mediaHandler.ServeAudio)

	// OPDS 1.2 Catalog (Basic Auth for mobile apps like KOReader, Moon+ Reader)
	opdsHandler := &handlers.OPDSHandler{DB: db, Auth: d.Auth, PublicURL: d.PublicURL, TrustedProxies: d.TrustedProxies}
	r.With(opdsHandler.OpdsAuth).Get("/opds/v1.2/catalog", opdsHandler.RootCatalog)
	r.With(opdsHandler.OpdsAuth).Get("/opds/v1.2/recent", opdsHandler.RecentFeed)
	r.With(opdsHandler.OpdsAuth).Get("/opds/v1.2/search", opdsHandler.SearchFeed)
	r.With(opdsHandler.OpdsAuth).Get("/opds/v1.2/reading", opdsHandler.ReadingFeed)
	r.With(opdsHandler.OpdsAuth).Get("/opds/v1.2/favorites", opdsHandler.FavoritesFeed)
	r.With(opdsHandler.OpdsAuth).Get("/opds/v1.2/lists", opdsHandler.ListsFeed)
	r.With(opdsHandler.OpdsAuth).Get("/opds/v1.2/lists/{id}", opdsHandler.ListWorksFeed)
	r.With(opdsHandler.OpdsAuth).Get("/opds/v1.2/series", opdsHandler.SeriesFeed)
	r.With(opdsHandler.OpdsAuth).Get("/opds/v1.2/series/{id}", opdsHandler.SeriesWorksFeed)
	r.With(opdsHandler.OpdsAuth).Get("/opds/v1.2/authors", opdsHandler.AuthorsFeed)
	r.With(opdsHandler.OpdsAuth).Get("/opds/v1.2/authors/{id}", opdsHandler.AuthorFeed)
	r.With(opdsHandler.OpdsAuth).Get("/opds/v1.2/categories", opdsHandler.CategoriesFeed)
	r.With(opdsHandler.OpdsAuth).Get("/opds/v1.2/categories/{id}", opdsHandler.CategoryFeed)

	// KOSync, the protocol KOReader syncs reading progress with (DEC-190). The device is told the address of this server and logs in with the
	// short password of a koreader access; the four calls are the ones of the server it ships with.
	kosync := &handlers.KosyncHandler{DB: db, Sessions: d.Sessions, StorageRoot: d.StoragePath, OnFailure: d.Auth.OnBasicFailure}
	r.Post("/kosync/users/create", kosync.Create)
	r.With(kosync.Auth).Get("/kosync/users/auth", kosync.Authorize)
	r.With(kosync.Auth).Put("/kosync/syncs/progress", kosync.PutProgress)
	r.With(kosync.Auth).Get("/kosync/syncs/progress/{document}", kosync.GetProgress)

	// Connecting a reading device by a code, like a TV app (DEC-194). The first half is not signed in, so it is limited by address: a device
	// asks for a code now and then, and for the answer every few seconds while a person approves it.
	device := &handlers.DeviceHandler{DB: db, Sessions: d.Sessions, PublicURL: d.PublicURL, TrustedProxies: d.TrustedProxies, SecretKey: d.SecretKey,
		Sources: handlers.HomeSources{
			Works: http.HandlerFunc(libHandler.GetWorks), Work: http.HandlerFunc(libHandler.GetWorkByID),
			Stats: http.HandlerFunc(statsHandler.GetStats), Notes: http.HandlerFunc(notesHandler.ListNotes), Categories: http.HandlerFunc(categories.List),
		}}
	deviceLimit := func(n int) func(http.Handler) http.Handler {
		return httprate.LimitBy(n, 1*time.Minute, appMiddleware.RateLimitKey(d.TrustedProxies))
	}
	r.With(deviceLimit(30)).Get("/device/info", device.Info)
	r.With(deviceLimit(10)).Post("/device/code", device.RequestCode)
	r.With(deviceLimit(60)).Post("/device/token", device.PollToken)
	r.With(d.Auth.WithBasic).Get("/device/config", device.Config)
	r.With(catalog, d.Auth.WithBasic).Get("/device/home", device.Home)
	r.With(catalog, d.Auth.WithBasic).Get("/device/works/{id}/files", device.WorkFiles)
	// What a reading device reads to draw its screens (DEC-197): the same handlers the web asks, mounted here so that the access of the device
	// (Basic, the short password of the pairing) opens them. Only reads; what the device writes is the progress, by KOSync.
	deviceRead := r.With(catalog, d.Auth.WithBasic)
	// The annotations of the owner, written by the device too (DEC-199): the highlights and notes it makes, deleted when it deletes them, and the list the
	// Códice has so that the two are the same.
	deviceNotes := &handlers.DeviceNotesHandler{DB: db, Kosync: kosync, StorageRoot: d.StoragePath}
	deviceRead.Get("/device/files/{fileId}/notes", deviceNotes.List)
	deviceRead.Put("/device/files/{fileId}/notes/{ref}", deviceNotes.Put)
	deviceRead.Delete("/device/files/{fileId}/notes/{ref}", deviceNotes.Delete)
	deviceRead.Get("/device/shelf", device.ShelfState)
	deviceRead.Get("/device/progress/files/{id}/compare", progressHandler.Compare)
	deviceRead.Get("/device/people", device.People)
	deviceRead.Get("/device/works", libHandler.GetWorks)
	deviceRead.Get("/device/categories", categories.List)
	deviceRead.Get("/device/collections", collectionsHandler.List)
	deviceRead.Get("/device/collections/{id}", collectionsHandler.Get)
	deviceRead.Get("/device/favorites", favoritesHandler.GetFavorites)
	deviceRead.Get("/device/notes", notesHandler.ListNotes)
	deviceRead.Get("/device/stats", statsHandler.GetStats)
	deviceRead.Get("/device/search", searchHandler.Search)
	deviceRead.Get("/device/people/{id}", peopleHandler.Page)
	r.With(auth, deviceLimit(20)).Get("/auth/device/{code}", device.Show)
	r.With(auth, deviceLimit(20)).Post("/auth/device/{code}/approve", device.Approve)
	r.With(auth, deviceLimit(20)).Post("/auth/device/{code}/deny", device.Deny)
	r.With(owner).Get("/admin/device-pairing", device.PairingSettings)
	r.With(owner).Put("/admin/device-pairing", device.SetPairingSettings)

	// Metadata search (proxies to worker HTTP server)
	r.With(auth).Get("/metadata/search", libHandler.SearchMetadata)

	// WebSocket (auth handled inside handler for upgrade)
	r.Get("/ws", d.WS.HandleWS)

	// Ensure covers directory exists
	coversPath := filepath.Join(d.StoragePath, "covers")
	os.MkdirAll(coversPath, 0755)

	// Covers and files also accept an app token over Basic (OPDS clients cannot
	// send a bearer token) and the short-lived ?rt= token used by <img>/<a>.
	authWithBasic := d.Auth.AssetsWithBasic

	// Files are served only when the catalog owns the path, and a retired work's
	// files only to owner and admin. Covers cache for a week (PERF-04); original
	// files are never cached (they can be large and can be removed).
	fileLookup, coverLookup := d.FileLookup, d.CoverLookup
	if fileLookup == nil {
		fileLookup = handlers.NewFileLookup(db)
	}
	if coverLookup == nil {
		coverLookup = handlers.NewCoverLookup(db)
	}
	// The stand-in for a work with no cover. It is part of the program, not of the library:
	// a fresh installation has no such file on disk.
	r.With(authWithBasic).Get("/covers/placeholder.svg", handlers.CoverPlaceholder)
	coversHandler := &handlers.FilesHandler{
		Root: coversPath, Lookup: coverLookup,
		CacheHeader: "public, max-age=604800, must-revalidate",
	}
	// A cover asked with ?w= comes reduced (OPDS clients on small screens ask for it); the reduced ones are kept outside the covers
	// folder, which goes into the backup, and can be thrown away at any time.
	r.With(authWithBasic).Method("GET", "/covers/*", &handlers.CoverThumbnailHandler{
		Next: coversHandler, Root: coversPath, Cache: filepath.Join(d.StoragePath, "cache", "thumbs"), Lookup: coverLookup,
		CacheHeader: "public, max-age=604800, must-revalidate",
	})
	r.With(authWithBasic).Method("GET", "/file/{id}", &handlers.FileByIDHandler{DB: db, StorageRoot: d.StoragePath})
	r.With(authWithBasic).Method("GET", "/files/*", &handlers.FilesHandler{
		Root: d.StoragePath, Lookup: fileLookup,
		CacheHeader: "no-cache, no-store, must-revalidate",
	})

	return r
}

// authRateLimiter is the limit on login and the other unauthenticated auth calls
// (SEC-09): 10 requests per minute per client. "Client" is the connection's address
// unless the connection comes from a trusted proxy, in which case it is the address
// that proxy reports (see middleware.ClientIP).
// StatusRequestsPerMinute is how many times a client may ask whether the server has been set up: the app asks at every
// load (more than once), so it is far above the attempts of a sign-in, and far below what would let it be used to load the
// server.
const StatusRequestsPerMinute = 120

// statusRateLimiter limits GET /auth/setup-status apart from the sign-in, per client like it.
func statusRateLimiter(trusted []netip.Prefix) func(http.Handler) http.Handler {
	return httprate.LimitBy(StatusRequestsPerMinute, 1*time.Minute, appMiddleware.RateLimitKey(trusted))
}

func authRateLimiter(trusted []netip.Prefix, rec *logins.Recorder) func(http.Handler) http.Handler {
	return httprate.LimitBy(10, 1*time.Minute, appMiddleware.RateLimitKey(trusted),
		// A refused request still goes into the record of sign-ins (DEC-121): someone being stopped is exactly what the
		// owner wants to see. Same answer as before.
		httprate.WithLimitHandler(func(w http.ResponseWriter, r *http.Request) {
			rec.Record(r.Context(), logins.Event{Result: logins.RateLimited, Method: logins.Local, IP: appMiddleware.RequestClientIP(r), UserAgent: r.UserAgent()})
			http.Error(w, http.StatusText(http.StatusTooManyRequests), http.StatusTooManyRequests)
		}))
}
