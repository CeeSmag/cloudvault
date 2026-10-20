# Graph Report - cloudvault  (2026-10-20)

## Corpus Check
- 224 files · ~184,910 words
- Verdict: corpus is large enough that graph structure adds value.
- Unclassified: 7 file(s) not represented in the graph (top: (none) 4, .css 2, .example 1)

## Summary
- 2262 nodes · 7351 edges · 97 communities (83 shown, 14 thin omitted)
- Extraction: 85% EXTRACTED · 15% INFERRED · 0% AMBIGUOUS · INFERRED: 1101 edges (avg confidence: 0.85)
- Token cost: 0 input · 0 output

## Community Hubs (Navigation)
- Bubble Tea Key Handling & Execution
- API Client Contract & Upload Tests
- Self-Installer & Setup Wizard
- Web Component Unit Tests
- File Grid & Context Menu UI
- Auth Flow & Startup Flag Tests
- Frontend API Client & Pinia Stores
- PDF.js Document Viewer
- App Shell & Router Navigation
- HTTP API Core Dependencies
- TUI Dashboard Panel Layout
- CLI Entrypoint & Version Tests
- TUI Fake Backend Test Harness
- System Health & Log RingBuffer
- Filesystem & Stream API Handlers
- TUI System Metrics & Journal Data
- Batch File Actions & Store Logic
- UFW Firewall & Self-Heal System
- Dashboard Backend & Doctor Checks
- TUI Braille & Meter Widgets
- File Explorer View Component
- System Tray & Media Thumbnails
- CSV & Markdown Preview Viewers
- HLS Video Transcoding Sessions
- Web HLS Video Player
- TUI Menu & Two-Column Model
- Trash Confirmation & Login View
- Playwright E2E Browser Specs
- Image Lightbox Preview Component
- FFmpeg HLS & Tailscale API Handlers
- TUI Snapshot & Flash Render Tests
- TUI Modals & QR Popup Layout
- Storage FileETag & Trash Operations
- TUI Binary Self-Heal & Upgrade
- Chunked Upload & Checksum Handlers
- SHA-256 Checksum & Damage Tests
- Auth Middleware & Route Guarding
- Explorer Navbar & Breadcrumbs
- TUI Config Save & Browser Launch
- TUI Fake Backend Interface
- TUI Async Commands & Tick Messages
- Local Network URL & Master Password
- Base Dialog & Modal Components
- TestMain Isolation & Config Paths
- Durable Upload Spool & Resume
- HMAC Session Token Authentication
- ESLint & Frontend Lint Config
- Embedded Tailscale tsnet Manager
- TUI Navigation & Scroll Flow Tests
- Web Package DevDependencies
- Streaming SHA-256 & Spool Verification
- Storage Reserve Guard & Directory Sync
- TypeScript Compiler Configuration
- Agent Rules & Architecture Governance
- VaultDrive Client API Specification
- Extended Attribute Checksum Caching
- Web Code Editor Component
- TCP KeepAlive & Auth Rate Limiter
- Calendar Version Script Tests
- TUI Text Input & Lipgloss Theme
- OS Junk Filtering & Scrub Candidates
- Project Overview & Security Policy
- Vite Build & Bundle Leak Checker
- Rename Item Modal Component
- Listen Address & LAN URL Helpers
- TUI Real Backend & Sudo Tests
- Web NPM Build Scripts
- TUI Setup Progress & Path Formatting
- Web Runtime Dependencies
- TUI Log Line Test Helpers
- Network Throughput TimeSeries
- Background Integrity Scrub & Damage State
- Tailscale Interactive Login Flow
- Playwright E2E Ephemeral Server Script
- Release Changelog & Feature History
- Design Tokens & Dark Theme Palette
- System Tray Status Icons
- Cross-Repo Handoff & Path Sandboxing
- GitHub Issue & PR Templates
- Hardware Acceleration Device Selection
- Active Stream Telemetry Tracker
- GitHub Actions CI Pipeline
- SafePath & Directory Sandboxing
- Integrity Scrub Mutex State
- Fake Tailscale Login Node Tests
- Image Resize & Thumbnail Tests
- FileSHA256 Cancellation Tests
- TUI Live Logs Dashboard Option
- Playwright Viewport Configuration
- End-to-End HTTP Smoke Test Script
- Automatic Calendar Version Script
- Full Application Build Script
- Service Status Check Script
- Go Module Definition

## God Nodes (most connected - your core abstractions)
1. `btModel` - 196 edges
2. `newBTTest()` - 80 edges
3. `btSize()` - 64 edges
4. `btPress()` - 57 edges
5. `Config` - 53 edges
6. `newIntegrityClient()` - 48 edges
7. `WriteError()` - 44 edges
8. `expectCode()` - 40 edges
9. `btGoto()` - 40 edges
10. `Storage` - 38 edges

## Surprising Connections (you probably didn't know these)
- `Private Security Vulnerability Reporting Contact Link` --conceptually_related_to--> `SECURITY.md Security Policy & Threat Model`  [INFERRED]
  .github/ISSUE_TEMPLATE/config.yml → SECURITY.md
- `promptSelfInstall()` --calls--> `LoadConfig()`  [EXTRACTED]
  cmd/cloudvault/install.go → internal/config/config.go
- `promptSelfInstall()` --calls--> `InstallOrEnableSystemdService()`  [EXTRACTED]
  cmd/cloudvault/install.go → internal/tui/types.go
- `TestDefaultListensOnLocalNetwork()` --calls--> `DefaultConfig()`  [EXTRACTED]
  cmd/cloudvault/listenaddr_test.go → internal/config/config.go
- `main()` --calls--> `LoadConfig()`  [EXTRACTED]
  cmd/cloudvault/main.go → internal/config/config.go

## Import Cycles
- None detected.

## Hyperedges (group relationships)
- **End-to-End File Integrity & Damage Detection Contract** — handoff_vaultdrive_contract, handoff_client_end_to_end_integrity_rationale, handoff_client_resumable_upload_protocol, handoff_client_download_verification, docs_client_api_upload_endpoint, docs_client_api_checksum_endpoint, changelog_damage_detection, changelog_integrity_scrub, changelog_upload_takeover [EXTRACTED 1.00]
- **Mandatory Go Architecture, Trunk-Only Git Workflow, and Calendar Versioning Governance** — rules_doc, agents_doc, claude_doc, contributing_doc, rules_standard_layout, rules_no_generic_packages, rules_error_wrapping, rules_race_and_test_isolation, rules_calendar_versioning, rules_trunk_only_branching [EXTRACTED 1.00]
- **Security, Host Isolation, and Zero-Leakage Model** — security_doc, security_hmac_session_auth, security_path_sandboxing, security_csp_and_cors, rules_zero_host_leakage, claude_test_safety_isolation, github_issue_template_bug_report_log_sanitization, github_pull_request_template_verification_checklist [EXTRACTED 1.00]
- **CI Verification, Browser E2E, Backend Analysis, and Smoke Test Pipeline** — github_workflows_ci_pipeline, github_workflows_ci_web_job, github_workflows_ci_webapp_e2e_job, github_workflows_ci_backend_job, github_workflows_ci_smoke_job, github_workflows_ci_staticcheck_toolchain_rationale [EXTRACTED 1.00]

## Communities (97 total, 14 thin omitted)

### Community 0 - "Bubble Tea Key Handling & Execution"
Cohesion: 0.07
Nodes (14): btRealHandover(), btRunCmd(), btKeyName(), btDoCmd(), btRefreshCmd(), TestBTEveryModalFitsEverySize(), TestBTWriteSnapshots(), btMaskKey() (+6 more)

### Community 1 - "API Client Contract & Upload Tests"
Cohesion: 0.10
Nodes (59): brokenBody, TestPingKeepsTheFlagsTheClientReads(), TestStatsFieldsTheDriveSizeIsBuiltFrom(), TestAcceptNeedsPostRefreshAndAnOptionalMatch(), TestSilentDamageIsReportedAndNotHidden(), TestStatsAndDashboardEndpointCountDamagedFiles(), TestTouchDoesNotHideDamage(), decode() (+51 more)

### Community 2 - "Self-Installer & Setup Wizard"
Cohesion: 0.09
Nodes (21): checkAndPromptSelfInstall(), copyBinary(), fitWidth(), hashFile(), installToSystemWide(), installToUserLocal(), isSameExecutable(), isSamePath() (+13 more)

### Community 3 - "Web Component Unit Tests"
Cohesion: 0.09
Nodes (27): vitest, @vue/test-utils, base, button(), field(), text(), type(), item (+19 more)

### Community 4 - "File Grid & Context Menu UI"
Cohesion: 0.06
Nodes (46): category, iconSize, props, canPreview, emit, handleDocumentClick(), handleKeyDown(), handleScroll() (+38 more)

### Community 5 - "Auth Flow & Startup Flag Tests"
Cohesion: 0.07
Nodes (53): TestStartupFlagsTheClientTestsUse(), loginAndGetToken(), setupTestServer(), TestAuthFlow(), TestFileSystemCRUD(), TestHLSStreamingAndSeekAndSubtitles(), TestPingEndpoint(), TestPingReportsBuildVersionAndCommit() (+45 more)

### Community 6 - "Frontend API Client & Pinia Stores"
Cohesion: 0.08
Nodes (28): pinia, api, ApiError, request(), send(), setUnauthorizedHandler(), audioRef, emit (+20 more)

### Community 7 - "PDF.js Document Viewer"
Cohesion: 0.05
Nodes (44): pdfjs-dist, assetUrl(), caseSensitive, closeSearch(), commitPageInput(), containerEl, dispatchFind(), emit (+36 more)

### Community 8 - "App Shell & Router Navigation"
Cohesion: 0.05
Nodes (35): lucide-vue-next, vue-router, authStore, isLoginPage, route, toastStore, copiedTs, copyTailscaleUrl() (+27 more)

### Community 9 - "HTTP API Core Dependencies"
Cohesion: 0.33
Nodes (3): ctxKey, ReprDigest(), TestReprDigestFormat()

### Community 10 - "TUI Dashboard Panel Layout"
Cohesion: 0.09
Nodes (29): btMenuSplit(), btShareRows(), btChooseLayout(), btDropWeakest(), btFitHints(), btFitSegments(), btFrame(), btJoinHints() (+21 more)

### Community 11 - "CLI Entrypoint & Version Tests"
Cohesion: 0.12
Nodes (9): collapseDashes(), MigrateHostname(), NormalizeHostname(), TestNormalizeHostname(), qrModules(), RenderQR(), TestRenderQR(), TestLoginMethodAndLegacyStatus() (+1 more)

### Community 12 - "TUI Fake Backend Test Harness"
Cohesion: 0.14
Nodes (43): btFrameOf(), btModalText(), btPress(), btSend(), btSize(), btType(), btGoto(), TestBTAuthKeyWarnsWhileLoggedIn() (+35 more)

### Community 13 - "System Health & Log RingBuffer"
Cohesion: 0.07
Nodes (24): HealthSummary, LogLevel, RingBuffer, formatListenAddr(), sanitizeHealthSummaryForClient(), getFilesystemType(), DoctorCheckItem, LogEntry (+16 more)

### Community 14 - "Filesystem & Stream API Handlers"
Cohesion: 0.14
Nodes (10): responseRecorder, WriteError(), WriteETagMismatch(), WriteFSError(), cancelStream(), unregisterStream(), goneDAV(), CheckNoneMatch() (+2 more)

### Community 15 - "TUI System Metrics & Journal Data"
Cohesion: 0.07
Nodes (22): fetchJournalLines(), storageProblem(), tuiPanicGuard(), getCloudVaultServiceStatus(), getCPUUsage(), getOSPrettyName(), getSystemMetrics(), getSystemUptimeFormatted() (+14 more)

### Community 16 - "Batch File Actions & Store Logic"
Cohesion: 0.09
Nodes (30): copySelected(), cutSelected(), fileStore, hasFolder, hudVisible, isTrashing, showTrashConfirm, toast (+22 more)

### Community 17 - "UFW Firewall & Self-Heal System"
Cohesion: 0.09
Nodes (27): FirewallAllowPort(), FirewallBlockPort(), FirewallSummary(), LANInterfaceAddrs(), LANSubnets(), ParseUFWNumbered(), ParseUFWRules(), PortListIncludes() (+19 more)

### Community 18 - "Dashboard Backend & Doctor Checks"
Cohesion: 0.10
Nodes (37): ActiveOptimizeInfo, DoctorReport, Config, emptyTrash(), exportDiagnosticReport(), newRealBackend(), onOffWord(), setStartupEnabled() (+29 more)

### Community 19 - "TUI Braille & Meter Widgets"
Cohesion: 0.09
Nodes (30): btIsHostname(), btMeterWidth(), btRow(), btBraille(), btBrailleCell(), btDots(), btGraphRows(), btGraphScale() (+22 more)

### Community 20 - "File Explorer View Component"
Cohesion: 0.06
Nodes (22): contextMenu, deletingItem, fileStore, fileUploadInput, folderUploadInput, handleDragEnter(), handleDragLeave(), handleDragOver() (+14 more)

### Community 21 - "System Tray & Media Thumbnails"
Cohesion: 0.10
Nodes (20): classifyDRMDevice(), extractPCISlots(), isPCISlot(), readSysfsUint64(), TestClassifyDualAMD_APUAndDiscrete(), AutostartPath(), DesktopExecQuote(), HasGraphicalSession() (+12 more)

### Community 22 - "CSV & Markdown Preview Viewers"
Cohesion: 0.07
Nodes (29): dompurify, marked, vue, emit, error, filteredRows, filterQuery, headers (+21 more)

### Community 23 - "HLS Video Transcoding Sessions"
Cohesion: 0.11
Nodes (21): hlsManager, hlsSession, loginState, buildHLSFFmpegArgs(), buildSessionFallbackChain(), normalizeRelPath(), registerStream(), BuildVideoTranscodingCheck() (+13 more)

### Community 24 - "Web HLS Video Player"
Cohesion: 0.07
Nodes (29): hls.js, activeItem, attachPlaybackSource(), currentMode, destroyHls(), directPlayUnsupportedReason, effectiveMode, emit (+21 more)

### Community 25 - "TUI Menu & Two-Column Model"
Cohesion: 0.11
Nodes (15): btMenuHeight(), btLabelWidth(), btMenuRows(), btNumTagWidth(), btTwoColumn(), btExportCmd(), btCount(), btOnOff() (+7 more)

### Community 26 - "Trash Confirmation & Login View"
Cohesion: 0.08
Nodes (30): confirmTrash(), errorMessage(), handleDeleteConfirm(), handlePaste(), authStore, errId, error, handleLogin() (+22 more)

### Community 27 - "Playwright E2E Browser Specs"
Cohesion: 0.24
Nodes (21): createFile(), createFolder(), dialog(), isPhone(), item(), menu(), menuItem(), open() (+13 more)

### Community 28 - "Image Lightbox Preview Component"
Cohesion: 0.10
Nodes (27): currentIndex, distance(), emit, fileStore, handleKeyDown(), handleTouchEnd(), handleTouchMove(), handleTouchStart() (+19 more)

### Community 29 - "FFmpeg HLS & Tailscale API Handlers"
Cohesion: 0.14
Nodes (15): runServer(), computeHLSSegmentDurations(), normalizeHLSQuality(), RequestID(), ServerError(), ClientIP(), IsVerboseDebug(), LogDebug() (+7 more)

### Community 30 - "TUI Snapshot & Flash Render Tests"
Cohesion: 0.14
Nodes (27): btPlain(), newBTTest(), TestBTDataMessageRefreshesTheSnapshot(), TestBTFlashFadesOnItsOwn(), newBTModel(), btAssertFrame(), btWidths(), TestBTBadgesStayNextToTheirLabels() (+19 more)

### Community 31 - "TUI Modals & QR Popup Layout"
Cohesion: 0.21
Nodes (16): btClipHeight(), btOverlay(), btQRFits(), btModalWidth(), btPopup(), btOneLine(), btCenter(), btFit() (+8 more)

### Community 32 - "Storage FileETag & Trash Operations"
Cohesion: 0.15
Nodes (7): FileETag(), MatchETag(), SetFileCreatedAttr(), Storage, generateTrashID(), FailedCutItem, TrashItem

### Community 33 - "TUI Binary Self-Heal & Upgrade"
Cohesion: 0.17
Nodes (27): copyBinary(), currentExecutable(), hashFile(), installedBinaryPath(), installedOrCurrent(), launchChecks(), relink(), repairInstallation() (+19 more)

### Community 34 - "Chunked Upload & Checksum Handlers"
Cohesion: 0.15
Nodes (19): spoolWriter, queryFlag(), WriteErrorCode(), adoptDeclared(), applyClientMtime(), declaredUpload(), formDeclared(), headerOrQuery() (+11 more)

### Community 35 - "SHA-256 Checksum & Damage Tests"
Cohesion: 0.18
Nodes (26): CheckFile(), RecordedChecksum(), damageFile(), recordedFile(), TestAcceptAdoptsTheBytesOnDisk(), TestAcceptWithoutExpectedHashAndWithoutRecord(), TestAChangedFileIsNotDamage(), TestConcurrentRefreshesOfADamagedFile() (+18 more)

### Community 36 - "Auth Middleware & Route Guarding"
Cohesion: 0.12
Nodes (16): ServerOptions, AllowMethods(), DebugLoggingMiddleware(), isCrossSite(), isDirectLocalRequest(), isSafeMethod(), newRequestID(), RecoverMiddleware() (+8 more)

### Community 37 - "Explorer Navbar & Breadcrumbs"
Cohesion: 0.07
Nodes (17): authStore, crumbsEl, currentSortLabel, emit, fileInputRef, fileStore, folderInputRef, isDesktopSortOpen (+9 more)

### Community 38 - "TUI Config Save & Browser Launch"
Cohesion: 0.10
Nodes (7): actionFollowJournal(), appliedText(), kick(), openURLInBrowser(), describeConfiguredUpload(), describeMB(), realBackend

### Community 39 - "TUI Fake Backend Interface"
Cohesion: 0.11
Nodes (4): btExportMsg, btFake, diagSnapshot, exportResult

### Community 40 - "TUI Async Commands & Tick Messages"
Cohesion: 0.11
Nodes (10): btOpenURLCmd(), btSetCmd(), btTickCmd(), btWaitUpdated(), btDataMsg, btJournalMsg, btResultMsg, btSudoMsg (+2 more)

### Community 41 - "Local Network URL & Master Password"
Cohesion: 0.11
Nodes (17): TestDefaultListensOnLocalNetwork(), main(), openWebAppInBrowser(), getLocalWebURL(), ensureMasterPassword(), readSecret(), copyMultipartChunk(), SaveConfig() (+9 more)

### Community 42 - "Base Dialog & Modal Components"
Cohesion: 0.10
Nodes (20): emit, onKeydown(), panel, props, requestClose(), titleId, confirm(), emit (+12 more)

### Community 43 - "TestMain Isolation & Config Paths"
Cohesion: 0.11
Nodes (21): checkIsolated(), TestHomeIsIsolated(), TestMain(), ConfigFilePath(), DefaultConfig(), DefaultStorageDir(), GetUserHome(), IsValidHardwareAccel() (+13 more)

### Community 44 - "Durable Upload Spool & Resume"
Cohesion: 0.20
Nodes (4): SyncFile(), ActiveUpload, IsValidUploadID(), uploadMetaPath()

### Community 45 - "HMAC Session Token Authentication"
Cohesion: 0.11
Nodes (11): AuthResult, AuthStatus, TokenStatus, AuthenticateCandidate(), AuthenticateRequest(), CheckSessionToken(), DefaultManager(), Manager (+3 more)

### Community 46 - "ESLint & Frontend Lint Config"
Cohesion: 0.12
Nodes (18): dayjs, eslint, @eslint/js, eslint-plugin-vue, globals, jsdom, postcss, tailwindcss (+10 more)

### Community 47 - "Embedded Tailscale tsnet Manager"
Cohesion: 0.20
Nodes (5): Manager, NewManager(), LiveInfo, LogFunc, ManagerOptions

### Community 48 - "TUI Navigation & Scroll Flow Tests"
Cohesion: 0.21
Nodes (16): btRefreshForTest(), btCurrent(), TestBTArrowsScrollEveryLongSurface(), TestBTBackLeavesEveryPage(), TestBTCursorMovesAndWraps(), TestBTDiagnosticToolsOpen(), TestBTDigitsMoveTheCursorAndEnterOpens(), TestBTEnterOnEveryAction() (+8 more)

### Community 49 - "Web Package DevDependencies"
Cohesion: 0.11
Nodes (18): devDependencies, eslint, @eslint/js, eslint-plugin-vue, globals, jsdom, @playwright/test, postcss (+10 more)

### Community 50 - "Streaming SHA-256 & Spool Verification"
Cohesion: 0.16
Nodes (8): HashFile(), hashReader(), VerifySpool(), TestVerifySpool(), ffmpegThumb(), GenerateExternalThumb(), pdfThumb(), ctxReader

### Community 51 - "Storage Reserve Guard & Directory Sync"
Cohesion: 0.15
Nodes (7): SyncDir(), TestSyncDirToleratesRealDirectoryAndReportsMissing(), clampUint64(), describeMB(), GuardedWriter, ReserveGuard, syncRenameDirs()

### Community 52 - "TypeScript Compiler Configuration"
Cohesion: 0.12
Nodes (16): compilerOptions, baseUrl, esModuleInterop, isolatedModules, jsx, lib, module, moduleResolution (+8 more)

### Community 53 - "Agent Rules & Architecture Governance"
Cohesion: 0.16
Nodes (16): AGENTS.md AI Coding Agent Guidance, Mandatory Agent Implementation Workflow (Verify, Commit on main, Run scripts/build.sh), Agent Safety & Placeholder Conventions, CLAUDE.md Repository Architecture & Commands Guide, Installed Service Binary (~/.local/lib/cloudvault/cloudvault) & Self-Repair, Single Binary Execution Modes (Dashboard, Headless Server, System Tray, Self-Installer), TestMain & checkIsolated() System Isolation Rules, Embedded Fallback HTML Page (Served When Web UI Bundle Not Built) (+8 more)

### Community 54 - "VaultDrive Client API Specification"
Cohesion: 0.16
Nodes (15): Authentication & Session Endpoints (/api/login, /api/session, /api/logout), Client Application Developer Guide (docs/client-api.md), Standardized JSON Error Codes & Status Reference, GET /api/fs/list (Cursor Paging, ETag Caching, Subdirectory dir_etag), Filesystem Mutation Endpoints (/api/fs/new, content, cut, copy, rename, touch), GET /api/ping Capability Negotiation & Feature Flags, GET /api/fs/raw & /files/* (HTTP Range Streaming & Digest Headers), GET /api/fs/stats Storage Accounting & Quota Calculation (+7 more)

### Community 55 - "Extended Attribute Checksum Caching"
Cohesion: 0.23
Nodes (13): CachedSHA256(), CarryChecksum(), checksumRecord(), clearDamaged(), damagedRecord(), getAttr(), readChecksumState(), setRecord() (+5 more)

### Community 56 - "Web Code Editor Component"
Cohesion: 0.15
Nodes (15): content, emit, error, handleKeyShortcut(), initialContent, isDirty, isLoading, isSaving (+7 more)

### Community 57 - "TCP KeepAlive & Auth Rate Limiter"
Cohesion: 0.16
Nodes (10): listenTCPWithKeepAlive(), CreateSessionToken(), LoginRetryAfter(), sleepOrStop(), instant(), NewKeepAliveListener(), formatProcessUptime(), getCloudVaultProcessUptime() (+2 more)

### Community 58 - "Calendar Version Script Tests"
Cohesion: 0.39
Nodes (9): versionRepo, newVersionRepo(), TestVersionCountsCommitsPerUTCDay(), TestVersionDateIsUTC(), TestVersionHasNoZeroPadding(), TestVersionHasTheDocumentedShape(), TestVersionMarksUncommittedChangesDirty(), TestVersionOutsideGitIsDev() (+1 more)

### Community 59 - "TUI Text Input & Lipgloss Theme"
Cohesion: 0.17
Nodes (9): btNewInput(), btStopLines(), btGradient(), btGradientRGB(), lerpRGB(), btEdit, btHwAccel, btJunkFilter (+1 more)

### Community 60 - "OS Junk Filtering & Scrub Candidates"
Cohesion: 0.21
Nodes (6): isTempName(), GetIgnoreOSJunk(), IsOSJunk(), FileInfo, scrubCandidate, StorageStats

### Community 61 - "Project Overview & Security Policy"
Cohesion: 0.16
Nodes (14): Bubble Tea v2 Terminal Dashboard Rewrite, Issue Template Configuration, Private Security Vulnerability Reporting Contact Link, Interactive btop-Style Terminal Dashboard (Bubble Tea TUI), CloudVault Self-Hosted Web File Manager Overview (README.md), Persistent Configuration Schema (~/.config/couldvault-config.json), First-Time Self-Installation Wizard & Master Password Setup, Local-Only System & Diagnostics API (/api/system/*) (+6 more)

### Community 62 - "Vite Build & Bundle Leak Checker"
Cohesion: 0.16
Nodes (7): vite, @vitejs/plugin-vue, dist, rules, walk(), PDFJS_ASSETS, PDFJS_DIR

### Community 63 - "Rename Item Modal Component"
Cohesion: 0.18
Nodes (11): emit, errId, error, fileStore, inputId, inputRef, isSubmitting, newName (+3 more)

### Community 64 - "Listen Address & LAN URL Helpers"
Cohesion: 0.22
Nodes (9): TestDialListenAddr(), TestLanWebURLs(), checkCloudVaultStatus(), dialListenAddr(), formatListenAddr(), lanInterfaceAddrs(), lanWebURLs(), lanInterfaceAddrs() (+1 more)

### Community 65 - "TUI Real Backend & Sudo Tests"
Cohesion: 0.27
Nodes (10): sudoError(), realTestBackend(), TestNonInteractiveSudoIsRestored(), TestRealBackendResetAllWhileServiceDown(), TestRealBackendSavesTheJunkFileFilter(), TestRealBackendSetConfig(), TestRealBackendTailscaleToggleWhileServiceDown(), TestSudoErrorIsOneLine() (+2 more)

### Community 66 - "Web NPM Build Scripts"
Cohesion: 0.18
Nodes (11): scripts, build, check:bundle, dev, lint, preview, test, test:e2e (+3 more)

### Community 67 - "TUI Setup Progress & Path Formatting"
Cohesion: 0.33
Nodes (6): btCapitalize(), btSetupBadge(), btSetupProgress(), btShortPath(), btStep, btStepState

### Community 68 - "Web Runtime Dependencies"
Cohesion: 0.20
Nodes (10): dependencies, dayjs, dompurify, hls.js, lucide-vue-next, marked, pdfjs-dist, pinia (+2 more)

### Community 69 - "TUI Log Line Test Helpers"
Cohesion: 0.28
Nodes (7): btAppendLogLine(), btAppendLogLines(), btFakeLogLines(), btKey(), btPageBody(), btPopulate(), newBTFake()

### Community 70 - "Network Throughput TimeSeries"
Cohesion: 0.36
Nodes (3): newTimeSeries(), timeSeries, tsSample

### Community 72 - "Tailscale Interactive Login Flow"
Cohesion: 0.36
Nodes (4): RunLoginFlow(), TestRunLoginFlow_FastPath(), TestRunLoginFlow_ForcedRestart(), LoginNode

### Community 73 - "Playwright E2E Ephemeral Server Script"
Cohesion: 0.25
Nodes (6): HOME, serve.sh script, TMPDIR, XDG_CACHE_HOME, XDG_CONFIG_HOME, XDG_DATA_HOME

### Community 74 - "Release Changelog & Feature History"
Cohesion: 0.29
Nodes (5): Stored File Damage Detection (damage-detection & user.cloudvault.damaged), Project Changelog (CHANGELOG.md), On-the-Fly VOD HLS Video Streaming & Multi-GPU Encoder Detection, Background Integrity Scrub (integrity_scrub & user.cloudvault.verified), Upload Takeover Feature (upload-takeover Cancels Stalled Writer)

### Community 75 - "Design Tokens & Dark Theme Palette"
Cohesion: 0.33
Nodes (6): Vue 3 + Pinia + Tailwind 4 Web SPA & Bundle Leak Check (check:bundle), Throwaway HOME Development & Verification Workflow, Contributor Guide (CONTRIBUTING.md), Design Tokens & Colour Palette Guide (docs/design-tokens.md), CloudVault Dark Theme Palette (vault, slate, primary Indian Red) & Tailwind 4 Scales, Vue 3 SPA Entry HTML (web/index.html)

### Community 76 - "System Tray Status Icons"
Cohesion: 0.57
Nodes (7): CloudVault Terracotta Cube Logo, Tray Off Icon (PNG Raster), Red Inactive Status Badge (#ef4444), Tray Off Icon (SVG), Green Active Status Badge (#22c55e), Tray On Icon (PNG Raster), Tray On Icon (SVG)

### Community 77 - "Cross-Repo Handoff & Path Sandboxing"
Cohesion: 0.33
Nodes (5): GET & POST /api/fs/checksum (SHA-256 Verification, Damage Detection, Accept), HANDOFF.md CloudVault <-> VaultDrive Shared Notes, SafePath Whole-Segment Dot Check (Allowing Multiple Dots Inside Filenames), CloudVault <-> VaultDrive Server-Client Contract, Strict Storage Root Path Sandboxing (Rejects .., NUL, Escaping Symlinks)

### Community 78 - "GitHub Issue & PR Templates"
Cohesion: 0.33
Nodes (6): Bug Report Issue Template, Issue Log Sanitization Rule (Remove Hostnames, IPs, Paths, Passwords), Feature Request Issue Template, Pull Request Template, PR Verification & No-Host-Leakage Checklist, Zero Host Leakage & RFC 5737 Placeholder Rule

### Community 79 - "Hardware Acceleration Device Selection"
Cohesion: 0.60
Nodes (4): availableManualDevices(), describeHardwareAccelFull(), hardwareAccelShortName(), normalizeHardwareAccel()

### Community 81 - "GitHub Actions CI Pipeline"
Cohesion: 0.40
Nodes (4): CI Backend Job (gofmt, go vet, staticcheck, go test -race, govulncheck), GitHub Actions CI Workflow, CI Web Job (lint, type-check, test, build, check:bundle, npm audit), CI Webapp E2E Job (Playwright Chromium on PC, Android, iPhone Viewports)

### Community 82 - "SafePath & Directory Sandboxing"
Cohesion: 0.40
Nodes (5): hasDotDotSegment(), IsWithin(), ItemExists(), SafePath(), TestStorage_SafePathDotsInsideNames()

### Community 86 - "FileSHA256 Cancellation Tests"
Cohesion: 0.67
Nodes (3): FileSHA256(), TestFileSHA256RecordsAndInvalidates(), TestFileSHA256RejectsDirectoriesAndHonoursCancel()

### Community 87 - "TUI Live Logs Dashboard Option"
Cohesion: 0.67
Nodes (3): TestWithLiveLogsOption(), WithLiveLogs(), DashboardOption

## Knowledge Gaps
- **47 isolated node(s):** `cloudvault`, `integrityClient`, `integrityClient`, `HOME`, `XDG_CONFIG_HOME` (+42 more)
  These have ≤1 connection - possible missing edges or undocumented components. (Counts symbols only; 536 node(s) total have ≤1 connection when file, concept and rationale nodes are included.)
- **14 thin communities (<3 nodes) omitted from report** — run `graphify query` to explore isolated nodes.

## Suggested Questions
_Questions this graph is uniquely positioned to answer:_

- **Why does `btModel` connect `Bubble Tea Key Handling & Execution` to `TUI Dashboard Panel Layout`, `TUI Fake Backend Test Harness`, `System Health & Log RingBuffer`, `TUI System Metrics & Journal Data`, `Dashboard Backend & Doctor Checks`, `TUI Braille & Meter Widgets`, `TUI Menu & Two-Column Model`, `FFmpeg HLS & Tailscale API Handlers`, `TUI Snapshot & Flash Render Tests`, `TUI Modals & QR Popup Layout`, `TUI Config Save & Browser Launch`, `TUI Fake Backend Interface`, `TUI Async Commands & Tick Messages`, `TUI Navigation & Scroll Flow Tests`, `Extended Attribute Checksum Caching`, `TCP KeepAlive & Auth Rate Limiter`, `TUI Text Input & Lipgloss Theme`, `TUI Setup Progress & Path Formatting`, `TUI Log Line Test Helpers`, `Network Throughput TimeSeries`, `Hardware Acceleration Device Selection`?**
  _High betweenness centrality (0.089) - this node is a cross-community bridge._
- **Are the 73 inferred relationships involving `newBTTest()` (e.g. with `newBTModel()` and `.run()`) actually correct?**
  _`newBTTest()` has 73 INFERRED edges - model-reasoned connections that need verification._
- **What connects `cloudvault`, `integrityClient`, `integrityClient` to the rest of the system?**
  _47 weakly-connected nodes found - possible documentation gaps or missing edges._
- **Should `Bubble Tea Key Handling & Execution` be split into smaller, more focused modules?**
  _Cohesion score 0.06574257425742575 - nodes in this community are weakly interconnected._
- **Why does `Config` connect `Dashboard Backend & Doctor Checks` to `Bubble Tea Key Handling & Execution`, `TUI Binary Self-Heal & Upgrade`, `Auth Middleware & Route Guarding`, `TUI Log Line Test Helpers`, `TUI Config Save & Browser Launch`, `TUI Fake Backend Interface`, `TUI Async Commands & Tick Messages`, `Local Network URL & Master Password`, `CLI Entrypoint & Version Tests`, `TestMain Isolation & Config Paths`, `System Health & Log RingBuffer`, `TUI Fake Backend Test Harness`, `Embedded Tailscale tsnet Manager`, `TUI System Metrics & Journal Data`, `FFmpeg HLS & Tailscale API Handlers`?**
  _High betweenness centrality (0.026) - this node is a cross-community bridge._
- **Should `API Client Contract & Upload Tests` be split into smaller, more focused modules?**
  _Cohesion score 0.09808612440191387 - nodes in this community are weakly interconnected._
- **Why does `btFake` connect `TUI Fake Backend Interface` to `TUI Log Line Test Helpers`, `Network Throughput TimeSeries`, `TUI System Metrics & Journal Data`, `Dashboard Backend & Doctor Checks`, `Integrity Scrub Mutex State`, `Streaming SHA-256 & Spool Verification`, `TUI Snapshot & Flash Render Tests`?**
  _High betweenness centrality (0.023) - this node is a cross-community bridge._