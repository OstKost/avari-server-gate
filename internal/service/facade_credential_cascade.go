package service

// Compatibility facade for the extracted credential and cascade packages.
// External callers continue to import internal/service; implementations live
// in internal/credential and internal/cascade.

import (
	"avari-server-gate/internal/cascade"
	"avari-server-gate/internal/credential"
)

type CredentialCommandRunner = credential.CredentialCommandRunner
type CredentialAdapter = credential.CredentialAdapter
type CredentialAdapters = credential.CredentialAdapters
type CredentialNodeConfig = credential.CredentialNodeConfig

func DefaultCredentialNodeConfig() CredentialNodeConfig {
	return credential.DefaultCredentialNodeConfig()
}
func ValidateCredentialNodeDomain(value string) error {
	return credential.ValidateCredentialNodeDomain(value)
}
func NewSystemCredentialAdapters(cfg CredentialNodeConfig, runner CredentialCommandRunner) *CredentialAdapters {
	return credential.NewSystemCredentialAdapters(cfg, runner)
}

type MieruCredentialAdapter = credential.MieruCredentialAdapter
type HysteriaCredentialAdapter = credential.HysteriaCredentialAdapter
type AWGCredentialAdapter = credential.AWGCredentialAdapter
type QeliCredentialAdapter = credential.QeliCredentialAdapter
type TrustTunnelCredentialAdapter = credential.TrustTunnelCredentialAdapter

const DefaultAWGCascadeModesMarkerPath = credential.DefaultAWGCascadeModesMarkerPath
const DefaultAWGCascadeModesRepairInterval = credential.DefaultAWGCascadeModesRepairInterval
const CredentialAPIv1 = credential.CredentialAPIv1
const HysteriaHTTPAuthv1 = credential.HysteriaHTTPAuthv1
const MieruCascadeAPIV1 = credential.MieruCascadeAPIV1
const AWGPoolsAPIV1 = credential.AWGPoolsAPIV1
const AWGCascadeModesV1 = credential.AWGCascadeModesV1
const QeliDirectV1 = credential.QeliDirectV1
const TrustTunnelDirectV1 = credential.TrustTunnelDirectV1
const DefaultCredentialPath = credential.DefaultCredentialPath

var ErrCredentialInvalid = credential.ErrCredentialInvalid
var ErrCredentialInvalidSpec = credential.ErrCredentialInvalidSpec
var ErrCredentialProtocolUnsupport = credential.ErrCredentialProtocolUnsupport
var ErrCredentialCapacity = credential.ErrCredentialCapacity
var ErrCredentialConflict = credential.ErrCredentialConflict
var ErrCredentialRevisionConflict = credential.ErrCredentialRevisionConflict
var ErrCredentialNotFound = credential.ErrCredentialNotFound
var ErrCredentialSecretUnavailable = credential.ErrCredentialSecretUnavailable
var ErrCredentialNodeDomain = credential.ErrCredentialNodeDomain
var ErrCredentialOperationNotFound = credential.ErrCredentialOperationNotFound
var ErrCredentialApplyFailed = credential.ErrCredentialApplyFailed
var ErrCredentialInternal = credential.ErrCredentialInternal
var ErrCredentialStateUnsafe = credential.ErrCredentialStateUnsafe
var ErrCredentialStateCorrupt = credential.ErrCredentialStateCorrupt
var ErrCredentialStateConflict = credential.ErrCredentialStateConflict
var ErrCredentialStateBusy = credential.ErrCredentialStateBusy
var ErrCredentialStateAfterCommit = credential.ErrCredentialStateAfterCommit
var ErrCredentialRevisionRetry = credential.ErrCredentialRevisionRetry

type CredentialProtocol = credential.CredentialProtocol

const CredentialProtocolMieru = credential.CredentialProtocolMieru
const CredentialProtocolHy2 = credential.CredentialProtocolHy2
const CredentialProtocolAWG = credential.CredentialProtocolAWG
const CredentialProtocolQeli = credential.CredentialProtocolQeli
const CredentialProtocolTrustTunnel = credential.CredentialProtocolTrustTunnel

type CredentialRoute = credential.CredentialRoute

const CredentialRouteDirect = credential.CredentialRouteDirect
const CredentialRouteCascade = credential.CredentialRouteCascade

type CredentialKind = credential.CredentialKind

const CredentialKindManaged = credential.CredentialKindManaged
const CredentialKindBreakglass = credential.CredentialKindBreakglass

type CredentialState = credential.CredentialState

const CredentialStateActive = credential.CredentialStateActive
const CredentialStateRevoked = credential.CredentialStateRevoked

type AWGCascadeMode = credential.AWGCascadeMode

const AWGCascadeModeSplit = credential.AWGCascadeModeSplit
const AWGCascadeModeFull = credential.AWGCascadeModeFull

type CredentialOperationType = credential.CredentialOperationType

const CredentialOperationCreate = credential.CredentialOperationCreate
const CredentialOperationRotate = credential.CredentialOperationRotate
const CredentialOperationRevoke = credential.CredentialOperationRevoke

type CredentialOperationState = credential.CredentialOperationState

const CredentialOperationPending = credential.CredentialOperationPending
const CredentialOperationApplied = credential.CredentialOperationApplied
const CredentialOperationFailed = credential.CredentialOperationFailed

type ProfileFormat = credential.ProfileFormat

const ProfileFormatMieruJSON = credential.ProfileFormatMieruJSON
const ProfileFormatHysteria2URI = credential.ProfileFormatHysteria2URI
const ProfileFormatHysteria2YAML = credential.ProfileFormatHysteria2YAML
const ProfileFormatAWGConf = credential.ProfileFormatAWGConf
const ProfileFormatQeliURI = credential.ProfileFormatQeliURI
const ProfileFormatTrustTunnelURI = credential.ProfileFormatTrustTunnelURI
const ProfileFormatTrustTunnelTOML = credential.ProfileFormatTrustTunnelTOML

type Credential = credential.Credential
type CredentialSpec = credential.CredentialSpec
type CredentialOperationError = credential.CredentialOperationError
type GateOperation = credential.GateOperation
type CredentialListResponse = credential.CredentialListResponse
type SecretResponse = credential.SecretResponse
type CreateCredentialRequest = credential.CreateCredentialRequest
type RotateCredentialRequest = credential.RotateCredentialRequest
type RevokeCredentialRequest = credential.RevokeCredentialRequest
type SecretRequest = credential.SecretRequest
type CredentialMutationResponse = credential.CredentialMutationResponse
type CredentialListFilter = credential.CredentialListFilter

const DefaultServiceHysteriaTokensPath = credential.DefaultServiceHysteriaTokensPath

type CredentialService = credential.CredentialService

func NewCredentialService(store *CredentialStore, adapters *CredentialAdapters) *CredentialService {
	return credential.NewCredentialService(store, adapters)
}
func NewSystemCredentialService(nodeCfg CredentialNodeConfig, runner CredentialCommandRunner) *CredentialService {
	return credential.NewSystemCredentialService(nodeCfg, runner)
}

var CredentialOperationErrorForReplay = credential.CredentialOperationErrorForReplay

type ServiceHysteriaToken = credential.ServiceHysteriaToken
type BreakglassSeed = credential.BreakglassSeed
type BreakglassSecret = credential.BreakglassSecret
type CredentialStore = credential.CredentialStore

func NewCredentialStore(path string) *CredentialStore {
	return credential.NewCredentialStore(path)
}

const UsageCountersV1 = credential.UsageCountersV1
const DefaultUsageStatePath = credential.DefaultUsageStatePath

type UsageEntry = credential.UsageEntry
type UsageSnapshot = credential.UsageSnapshot
type UsageCollector = credential.UsageCollector

func NewUsageCollector(path string, creds *CredentialService, runner CredentialCommandRunner, cfg CredentialNodeConfig) *UsageCollector {
	return credential.NewUsageCollector(path, creds, runner, cfg)
}

const DefaultCascadeStatePath = cascade.DefaultCascadeStatePath

var ErrCascadeInvalid = cascade.ErrCascadeInvalid
var ErrCascadeStateInvalid = cascade.ErrCascadeStateInvalid
var ErrCascadeStateUnsafe = cascade.ErrCascadeStateUnsafe
var ErrCascadeStateCorrupt = cascade.ErrCascadeStateCorrupt
var ErrCascadeStateConflict = cascade.ErrCascadeStateConflict
var ErrCascadeStateBusy = cascade.ErrCascadeStateBusy
var ErrCascadeRecoveryRequired = cascade.ErrCascadeRecoveryRequired

type CascadeProtocol = cascade.CascadeProtocol

const CascadeProtocolMieru = cascade.CascadeProtocolMieru
const CascadeProtocolHysteria2 = cascade.CascadeProtocolHysteria2
const CascadeProtocolAmneziaWG = cascade.CascadeProtocolAmneziaWG

type CascadeExit = cascade.CascadeExit
type CascadeDefinition = cascade.CascadeDefinition
type CascadePhase = cascade.CascadePhase

const CascadePhaseConfigured = cascade.CascadePhaseConfigured
const CascadePhaseApplying = cascade.CascadePhaseApplying
const CascadePhaseActive = cascade.CascadePhaseActive
const CascadePhaseUnavailable = cascade.CascadePhaseUnavailable
const CascadePhaseUnknown = cascade.CascadePhaseUnknown

type CascadeExitHealthState = cascade.CascadeExitHealthState

const CascadeHealthUnknown = cascade.CascadeHealthUnknown
const CascadeHealthHealthy = cascade.CascadeHealthHealthy
const CascadeHealthUnhealthy = cascade.CascadeHealthUnhealthy

type CascadeExitHealth = cascade.CascadeExitHealth
type CascadeSwitchRecord = cascade.CascadeSwitchRecord
type Cascade = cascade.Cascade
type CascadeOperationRecord = cascade.CascadeOperationRecord
type CascadeState = cascade.CascadeState
type CascadeStore = cascade.CascadeStore

func NewCascadeStore(path string) *CascadeStore {
	return cascade.NewCascadeStore(path)
}

var ErrCascadeNotConfigured = cascade.ErrCascadeNotConfigured
var ErrCascadeExitUnavailable = cascade.ErrCascadeExitUnavailable
var ErrCascadeActuationUnavailable = cascade.ErrCascadeActuationUnavailable
var ErrCascadeActuationFailed = cascade.ErrCascadeActuationFailed
var ErrCascadeObservationFailed = cascade.ErrCascadeObservationFailed
var ErrCascadeNotConfirmed = cascade.ErrCascadeNotConfirmed

type CascadeActuator = cascade.CascadeActuator
type CascadeController = cascade.CascadeController

func NewCascadeController(store *CascadeStore, actuator CascadeActuator) *CascadeController {
	return cascade.NewCascadeController(store, actuator)
}

type CascadeRecoveryResult = cascade.CascadeRecoveryResult

const CascadeRecoveryConfirmed = cascade.CascadeRecoveryConfirmed
const CascadeRecoveryRestored = cascade.CascadeRecoveryRestored
const CascadeRecoveryUnavailable = cascade.CascadeRecoveryUnavailable
const CascadeRecoveryUnknown = cascade.CascadeRecoveryUnknown
const CascadeRecoverySkipped = cascade.CascadeRecoverySkipped

var ErrCascadeProbeUnavailable = cascade.ErrCascadeProbeUnavailable
var ErrCascadeExitNotHealthy = cascade.ErrCascadeExitNotHealthy
var ErrCascadeStaleObservation = cascade.ErrCascadeStaleObservation
var ErrCascadePolicyUnavailable = cascade.ErrCascadePolicyUnavailable

type CascadeProbe = cascade.CascadeProbe
type CascadeMonitor = cascade.CascadeMonitor
type CascadeMonitorResult = cascade.CascadeMonitorResult

func NewCascadeMonitor(ctrl *CascadeController) *CascadeMonitor {
	return cascade.NewCascadeMonitor(ctrl)
}

var ErrCascadeOperationConflict = cascade.ErrCascadeOperationConflict
var ErrCascadeVersionConflict = cascade.ErrCascadeVersionConflict

type CascadeApplySpec = cascade.CascadeApplySpec
type CascadeHealthPolicy = cascade.CascadeHealthPolicy

func DefaultCascadeHealthPolicy() CascadeHealthPolicy {
	return cascade.DefaultCascadeHealthPolicy()
}

type CascadeSplitAction = cascade.CascadeSplitAction

const CascadeSplitActionDirect = cascade.CascadeSplitActionDirect
const CascadeSplitActionCascade = cascade.CascadeSplitActionCascade

type CascadeSplitRule = cascade.CascadeSplitRule
type CascadeSplitPolicy = cascade.CascadeSplitPolicy

func DefaultCascadeSplitPolicy() CascadeSplitPolicy {
	return cascade.DefaultCascadeSplitPolicy()
}

type CascadeDestination = cascade.CascadeDestination

func EvaluateCascadeSplit(policy CascadeSplitPolicy, dest CascadeDestination) (CascadeSplitAction, error) {
	return cascade.EvaluateCascadeSplit(policy, dest)
}

var ErrCascadeProbeFailed = cascade.ErrCascadeProbeFailed

type SystemCascadeProbe = cascade.SystemCascadeProbe

func NewSystemCascadeProbe() *SystemCascadeProbe {
	return cascade.NewSystemCascadeProbe()
}

type AWGSplitStatus = cascade.AWGSplitStatus
type AWGSplitObserver = cascade.AWGSplitObserver

func NewAWGSplitObserver() *AWGSplitObserver {
	return cascade.NewAWGSplitObserver()
}
func NewAWGSplitObserverWithPaths(statusPath, configPath string) *AWGSplitObserver {
	return cascade.NewAWGSplitObserverWithPaths(statusPath, configPath)
}

const DefaultCascadeActuatorConfigPath = cascade.DefaultCascadeActuatorConfigPath

var ErrCascadeSystemConfig = cascade.ErrCascadeSystemConfig

type CascadeUIDBinding = cascade.CascadeUIDBinding
type CascadeAWGBinding = cascade.CascadeAWGBinding
type SystemCascadeConfig = cascade.SystemCascadeConfig

var DefaultCascadeProbeTargets = cascade.DefaultCascadeProbeTargets

type SystemCascadeActuator = cascade.SystemCascadeActuator

func NewSystemCascadeActuator() *SystemCascadeActuator {
	return cascade.NewSystemCascadeActuator()
}
