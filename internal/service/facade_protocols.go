package service

// Compatibility facade for extracted protocol packages. Implementations live in
// internal/protocol/{mieru,hysteria,awg,vless}; the command composition root
// wires concrete controllers and the service package remains the API surface.

import (
	"context"
	"time"

	"avari-server-gate/internal/protocol/awg"
	"avari-server-gate/internal/protocol/hysteria"
	"avari-server-gate/internal/protocol/mieru"
	"avari-server-gate/internal/protocol/vless"
)

const ExpectedMitaVersion = mieru.ExpectedMitaVersion
const ExpectedMitaDebSha = mieru.ExpectedMitaDebSha
const OfficialMitaDebURL = mieru.OfficialMitaDebURL

var ErrUnsupportedOS = mieru.ErrUnsupportedOS
var ErrChecksumMismatch = mieru.ErrChecksumMismatch
var ErrUnsupportedVersion = mieru.ErrUnsupportedVersion
var ErrAlreadyInstalled = mieru.ErrAlreadyInstalled
var ErrInstallationFailed = mieru.ErrInstallationFailed

type InstallerService = mieru.InstallerService

func NewInstallerService(controller MitaController) *InstallerService {
	return mieru.NewInstallerService(controller)
}
func VerifyFileSHA256(filePath, expectedSha string) (bool, string, error) {
	return mieru.VerifyFileSHA256(filePath, expectedSha)
}
func DownloadOfficialDeb(destPath string) error {
	return mieru.DownloadOfficialDeb(destPath)
}

type MitaController = mieru.MitaController
type SystemMitaController = mieru.SystemMitaController

func NewSystemMitaController() *SystemMitaController {
	return mieru.NewSystemMitaController()
}

const DefaultHysteriaBinaryPath = hysteria.DefaultHysteriaBinaryPath
const DefaultHysteriaConfigPath = hysteria.DefaultHysteriaConfigPath
const DefaultHysteriaServicePath = hysteria.DefaultHysteriaServicePath
const DefaultHysteriaCertPath = hysteria.DefaultHysteriaCertPath
const DefaultHysteriaKeyPath = hysteria.DefaultHysteriaKeyPath
const OfficialHysteriaBinaryURL = hysteria.OfficialHysteriaBinaryURL
const OfficialHysteriaScriptURL = hysteria.OfficialHysteriaScriptURL

var ErrHysteriaNotInstalled = hysteria.ErrHysteriaNotInstalled
var ErrHysteriaAlreadySetup = hysteria.ErrHysteriaAlreadySetup

type HysteriaStatus = hysteria.HysteriaStatus

const SlaveHysteriaAuthURL = hysteria.SlaveHysteriaAuthURL

type HysteriaConfig = hysteria.HysteriaConfig
type HysteriaClientExport = hysteria.HysteriaClientExport
type HysteriaController = hysteria.HysteriaController
type SystemHysteriaController = hysteria.SystemHysteriaController

func NewSystemHysteriaController() *SystemHysteriaController {
	return hysteria.NewSystemHysteriaController()
}
func GenerateSelfSignedCert(certPath, keyPath, hostname string) error {
	return hysteria.GenerateSelfSignedCert(certPath, keyPath, hostname)
}

const DefaultAWGDir = awg.DefaultAWGDir
const DefaultAWGManageScript = awg.DefaultAWGManageScript
const DefaultAWGServerConfig = awg.DefaultAWGServerConfig
const DefaultAWGPort = awg.DefaultAWGPort
const DefaultAWGProtocol = awg.DefaultAWGProtocol
const DefaultAWGInstallState = awg.DefaultAWGInstallState
const AWGInstallPhaseIdle = awg.AWGInstallPhaseIdle
const AWGInstallPhaseInstalling = awg.AWGInstallPhaseInstalling
const AWGInstallPhasePausedRebootRequired = awg.AWGInstallPhasePausedRebootRequired
const AWGInstallPhaseVerifying = awg.AWGInstallPhaseVerifying
const AWGInstallPhaseInstalled = awg.AWGInstallPhaseInstalled
const AWGInstallPhaseFailed = awg.AWGInstallPhaseFailed

type AmneziaWGInstallResult = awg.AmneziaWGInstallResult
type AmneziaWGStatus = awg.AmneziaWGStatus
type AmneziaWGClient = awg.AmneziaWGClient
type AmneziaWGController = awg.AmneziaWGController
type SystemAmneziaWGController = awg.SystemAmneziaWGController

func NewSystemAmneziaWGController() *SystemAmneziaWGController {
	return awg.NewSystemAmneziaWGController()
}

var ErrInvalidAWGClient = awg.ErrInvalidAWGClient
var ErrAWGClientNotFound = awg.ErrAWGClientNotFound

const DefaultAWGInstallTimeout = awg.DefaultAWGInstallTimeout

var ErrAWGInstallInProgress = awg.ErrAWGInstallInProgress
var ErrAWGInstallTimeout = awg.ErrAWGInstallTimeout
var ErrAWGInstallFailed = awg.ErrAWGInstallFailed
var ErrAWGInstallVerification = awg.ErrAWGInstallVerification

func ConfiguredAWGInstallTimeout() time.Duration {
	return awg.ConfiguredAWGInstallTimeout()
}

type MigrationJournal = vless.MigrationJournal

func WriteMigrationJournal(path string, record MigrationJournal) error {
	return vless.WriteMigrationJournal(path, record)
}
func ReadMigrationJournal(path string) (*MigrationJournal, error) {
	return vless.ReadMigrationJournal(path)
}

const DefaultVlessBinaryPath = vless.DefaultVlessBinaryPath
const DefaultVlessConfigPath = vless.DefaultVlessConfigPath
const DefaultVlessServicePath = vless.DefaultVlessServicePath
const DefaultVlessServiceName = vless.DefaultVlessServiceName
const DefaultVlessPort = vless.DefaultVlessPort
const DefaultVlessSNI = vless.DefaultVlessSNI
const DefaultVlessFlow = vless.DefaultVlessFlow
const DefaultVlessFingerprint = vless.DefaultVlessFingerprint
const PinnedVlessXrayVersion = vless.PinnedVlessXrayVersion
const VlessXrayInstallURL = vless.VlessXrayInstallURL

var ErrVlessNotInstalled = vless.ErrVlessNotInstalled
var ErrVlessNotConfigured = vless.ErrVlessNotConfigured

type VlessStatus = vless.VlessStatus
type VlessConfig = vless.VlessConfig
type VlessClientExport = vless.VlessClientExport
type VlessController = vless.VlessController
type SystemVlessController = vless.SystemVlessController

func NewSystemVlessController() *SystemVlessController {
	return vless.NewSystemVlessController()
}
func GenerateVlessKeys() (privateKey, publicKey, shortId string, err error) {
	return vless.GenerateVlessKeys()
}
func DerivePublicKeyFromPrivate(privKeyB64 string) (string, error) {
	return vless.DerivePublicKeyFromPrivate(privKeyB64)
}
func GenerateUUID() (string, error) {
	return vless.GenerateUUID()
}

var ErrVlessClientNotFound = vless.ErrVlessClientNotFound

type VlessClient = vless.VlessClient

var ErrMigrationConflict = vless.ErrMigrationConflict
var ErrMigrationSource = vless.ErrMigrationSource

type MigrationPlan = vless.MigrationPlan

var ErrMigrationSwitchRolledBack = vless.ErrMigrationSwitchRolledBack

func ArchiveRecoveredNoopJournal(ctx context.Context, legacyPath, gatePath, planID, expectedLegacySHA, expectedGateSHA string) (string, error) {
	return vless.ArchiveRecoveredNoopJournal(ctx, legacyPath, gatePath, planID, expectedLegacySHA, expectedGateSHA)
}
