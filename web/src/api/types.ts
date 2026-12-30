/**
 * Удобные алиасы над сгенерированными типами OpenAPI.
 * Файл `src/generated/control-plane.d.ts` генерируется командой `npm run generate:api`
 * из `api/control-plane.openapi.yaml` и вручную не редактируется.
 */
import type { components } from '../generated/control-plane';

export type Schemas = components['schemas'];

export type Protocol = Schemas['Protocol'];
export type Route = Schemas['Route'];
export type ProfileStatus = Schemas['ProfileStatus'];
export type OperationStatus = Schemas['OperationStatus'];
export type OperationType = Schemas['OperationType'];
export type UserStatus = Schemas['UserStatus'];
export type ErrorCode = Schemas['ErrorCode'];
export type ErrorResponse = Schemas['ErrorResponse'];
export type RegisterRequest = Schemas['RegisterRequest'];
export type RegisterResponse = Schemas['RegisterResponse'];
export type LoginRequest = Schemas['LoginRequest'];
export type User = Schemas['User'];
export type AdminUser = Schemas['AdminUser'];
export type SessionResponse = Schemas['SessionResponse'];
export type MeResponse = Schemas['MeResponse'];
export type NotificationItem = Schemas['NotificationItem'];
export type NotificationListResponse = Schemas['NotificationListResponse'];
export type AdminNotificationCounters = Schemas['AdminNotificationCounters'];
export type AdminNotificationsResponse = Schemas['AdminNotificationsResponse'];
export type StepUpRequest = Schemas['StepUpRequest'];
export type StepUpResponse = Schemas['StepUpResponse'];
export type StepUpOtpRequest = Schemas['StepUpOtpRequest'];
export type StepUpOtpResponse = Schemas['StepUpOtpResponse'];
export type StepUpOtpStatusResponse = Schemas['StepUpOtpStatusResponse'];
export type PasskeyOptionsResponse = Schemas['PasskeyOptionsResponse'];
export type PasskeyVerifyRequest = Schemas['PasskeyVerifyRequest'];
export type PasskeyRegisterVerifyRequest = Schemas['PasskeyRegisterVerifyRequest'];
export type Passkey = Schemas['Passkey'];
export type PasskeyListResponse = Schemas['PasskeyListResponse'];
export type TelegramInitDataRequest = Schemas['TelegramInitDataRequest'];
export type TelegramLinkRequest = Schemas['TelegramLinkRequest'];
export type TelegramLinkCodeResponse = Schemas['TelegramLinkCodeResponse'];
export type TelegramLinkResponse = Schemas['TelegramLinkResponse'];
export type PasswordForgotRequest = Schemas['PasswordForgotRequest'];
export type PasswordForgotResponse = Schemas['PasswordForgotResponse'];
export type PasswordResetRequest = Schemas['PasswordResetRequest'];
export type PasswordResetResponse = Schemas['PasswordResetResponse'];
export type RegistrationRequest = Schemas['RegistrationRequest'];
export type BootstrapProvisioning = Schemas['BootstrapProvisioning'];
export type MyRegistrationResponse = Schemas['MyRegistrationResponse'];
export type VisitSurface = Schemas['VisitSurface'];
export type RecordVisitRequest = Schemas['RecordVisitRequest'];
export type RecordVisitResponse = Schemas['RecordVisitResponse'];
export type RegistrationListResponse = Schemas['RegistrationListResponse'];
export type ApproveRegistrationRequest = Schemas['ApproveRegistrationRequest'];
export type RejectRegistrationRequest = Schemas['RejectRegistrationRequest'];
export type ApproveRegistrationResponse = Schemas['ApproveRegistrationResponse'];
export type AdminConfirmRequest = Schemas['AdminConfirmRequest'];
export type AdminUserUpdateRequest = Schemas['AdminUserUpdateRequest'];
export type AccessGroup = Schemas['AccessGroup'];
export type AccessGroupListResponse = Schemas['AccessGroupListResponse'];
export type AccessGroupCreateRequest = Schemas['AccessGroupCreateRequest'];
export type AccessGroupUpdateRequest = Schemas['AccessGroupUpdateRequest'];
export type AccessGroupDeleteRequest = Schemas['AccessGroupDeleteRequest'];
export type SetUserAccessGroupsRequest = Schemas['SetUserAccessGroupsRequest'];
export type SetUserAccessGroupsResponse = Schemas['SetUserAccessGroupsResponse'];
export type UserListResponse = Schemas['UserListResponse'];
export type QuotaSummary = Schemas['QuotaSummary'];
export type QuotaOverride = Schemas['QuotaOverride'];
export type RecoveryCodeResponse = Schemas['RecoveryCodeResponse'];
export type RevokeSessionsResponse = Schemas['RevokeSessionsResponse'];
export type AvailabilityReason = Schemas['AvailabilityReason'];
export type NodeDisplay = Schemas['NodeDisplay'];
export type DirectAvailability = Schemas['DirectAvailability'];
export type ExitPoolState = Schemas['ExitPoolState'];
export type ExitState = Schemas['ExitState'];
export type ActiveExit = Schemas['ActiveExit'];
export type CascadeMode = 'split' | 'full';
export type CascadeAvailability = Schemas['CascadeAvailability'] & { awg_cascade_modes?: boolean };
export type ProtocolAvailability = Schemas['ProtocolAvailability'];
export type AvailabilityResponse = Schemas['AvailabilityResponse'];
export type ProfileNode = Schemas['ProfileNode'];
export type Profile = Schemas['Profile'] & { cascade_mode?: CascadeMode };
export type CreateProfileRequest = Schemas['CreateProfileRequest'] & { cascade_mode?: CascadeMode };
export type CreateProfileResponse = Schemas['CreateProfileResponse'];
export type ProfileMutationRequest = Schemas['ProfileMutationRequest'] & { cascade_mode?: CascadeMode };
export type OperationAcceptedResponse = Schemas['OperationAcceptedResponse'];
export type SecretResponse = Schemas['SecretResponse'];
export type Operation = Schemas['Operation'];
export type ProfileListResponse = Schemas['ProfileListResponse'];
export type AdminProfileListResponse = Schemas['AdminProfileListResponse'];
export type OperationListResponse = Schemas['OperationListResponse'];
export type NodeHealth = Schemas['NodeHealth'];
export type ProbeCheck = Schemas['ProbeCheck'];
export type NodeDiagnostic = Schemas['NodeDiagnostic'];
export type NodeDiagnosticsResponse = Schemas['NodeDiagnosticsResponse'];
export type HealthMatrixResponse = Schemas['HealthMatrixResponse'];
export type NodeHealthSummary = Schemas['NodeHealthSummary'];
export type NodeHealthResponse = Schemas['NodeHealthResponse'];
export type HealthAssessment = Schemas['HealthAssessment'];
export type HealthRecheck = Schemas['HealthRecheck'];
export type HealthCheck = Schemas['HealthCheck'];
export type DiagnosticsStatusResponse = Schemas['DiagnosticsStatusResponse'];
export type DiagnosticsControlPoint = Schemas['DiagnosticsControlPoint'];
export type DiagnosticsExternalProbe = Schemas['DiagnosticsExternalProbe'];
export type DiagnosticsTLSProbe = Schemas['DiagnosticsTLSProbe'];
export type NodeCapability = Schemas['NodeCapability'];
export type Node = Schemas['Node'];
export type NodeListResponse = Schemas['NodeListResponse'];
export type NodeUpdateRequest = Schemas['NodeUpdateRequest'];
export type NodeCapabilityInput = Schemas['NodeCapabilityInput'];
export type NodeCapabilitiesUpdateRequest = Schemas['NodeCapabilitiesUpdateRequest'];
export type FailoverPolicyDisplay = Schemas['FailoverPolicyDisplay'];
export type AWGSplitStatus = Schemas['AWGSplitStatus'];
export type AWGEntrySplitView = Schemas['AWGEntrySplitView'];
export type CascadeProtocolView = Schemas['CascadeProtocolView'];
export type CascadeOverviewResponse = Schemas['CascadeOverviewResponse'];
export type CascadeSwitchRequest = Schemas['CascadeSwitchRequest'];
export type CascadeSwitchResponse = Schemas['CascadeSwitchResponse'];
export type AuditEvent = Schemas['AuditEvent'];
export type AuditListResponse = Schemas['AuditListResponse'];
export type MyUsageProfile = Schemas['MyUsageProfile'];
export type MyUsageResponse = Schemas['MyUsageResponse'];
export type MyBillingResponse = Schemas['MyBillingResponse'];
export type BillingTransaction = Schemas['BillingTransaction'];
export type BillingPlan = Schemas['BillingPlan'];
export type BillingEstimate = Schemas['BillingEstimate'];
export type BillingNotice = Schemas['BillingNotice'];
export type BillingNoticeResponse = Schemas['BillingNoticeResponse'];
export type BillingPaymentNoticeRequest = Schemas['BillingPaymentNoticeRequest'];
export type BillingSettings = Schemas['BillingSettings'];
export type BillingSettingsUpdateRequest = Schemas['BillingSettingsUpdateRequest'];
export type BillingTopupRequest = Schemas['BillingTopupRequest'];
export type BillingAdjustRequest = Schemas['BillingAdjustRequest'];

export interface BillingAdminUser {
  user_id: string;
  login: string;
  role: string;
  status: string;
  billing_role: 'standard' | 'premium' | 'exclusive';
  balance_lmt: number;
  monthly_amount_lmt: number;
  plan_profiles: number;
  plan_traffic_bytes: number;
  estimate_monthly_lmt: number;
  estimate_profiles: number;
  estimate_traffic_bytes: number;
}

export interface BillingAdminNode {
  node_id: string;
  slug: string;
  display_name: string;
  enabled: boolean;
  billing_exclusive: boolean;
  monthly_cost_lmt: number;
}

export interface AdminBillingOverview {
  currency: string;
  symbol: string;
  period: string;
  settings: BillingSettings;
  monthly_cost_lmt: number;
  nodes: BillingAdminNode[];
  users: BillingAdminUser[];
  notices: BillingNotice[];
  usage_nodes: { node_id: string; last_success_at: string | null; last_error: string; updated_at: string }[];
  preview: { total_lmt: number; charges: { user_id: string; monthly_amount_lmt: number; profiles_with_traffic: number; traffic_bytes: number }[] };
}

export { PROTOCOLS, ROUTES, PROTOCOL_LABELS, ROUTE_LABELS } from '../generated/protocols';

export const STATUS_LABELS: Record<ProfileStatus, string> = {
  provisioning: 'создаётся',
  active: 'активен',
  unavailable: 'не работает / сервер недоступен',
  rotation_pending: 'ротация выполняется',
  revocation_pending: 'отзыв выполняется',
  revoked: 'отозван',
  failed: 'ошибка',
};

export interface TelegramDeepLinkResponse {
  token: string;
  deep_link: string;
  expires_at: string;
}

export interface TelegramBotLoginStartResponse {
  deep_link: string;
  poll_token: string;
  expires_at: string;
}

export interface AvailabilityNotificationsSettings {
  enabled: boolean;
}

export type TelegramBotLoginExchangeResponse = SessionResponse | { status: 'pending' };

// ---- MCP agents ----
export type MCPToken = Schemas['MCPToken'];
export type MCPTokenListResponse = Schemas['MCPTokenListResponse'];
export type MCPTokenCreateRequest = Schemas['MCPTokenCreateRequest'];
export type MCPTokenCreatedResponse = Schemas['MCPTokenCreatedResponse'];
export type MCPActionStatus = Schemas['MCPActionStatus'];
export type MCPAction = Schemas['MCPAction'];
export type MCPActionListResponse = Schemas['MCPActionListResponse'];

export type MCPAdminToken = Schemas['MCPAdminToken'];
export type MCPAdminStats = Schemas['MCPAdminStats'];
export type MCPAdminOverview = Schemas['MCPAdminOverview'];
export type MCPAdminRevokeResponse = Schemas['MCPAdminRevokeResponse'];

export type MCPExportMeta = Schemas['MCPExportMeta'];
export type MCPAdminToolUsage = Schemas['MCPAdminToolUsage'];

export interface AvailabilityHistory {
  slot: number;
  items: Array<{ slot: number; healthy: number; degraded: number; unhealthy: number; unknown: number }>;
}
