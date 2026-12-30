import type { HttpClient, HttpResponse } from './http';
import type {
  AdminConfirmRequest,
  AdminNotificationsResponse,
  AdminProfileListResponse,
  AdminBillingOverview,
  AdminUser,
  AdminUserUpdateRequest,
  AccessGroup,
  AccessGroupListResponse,
  AccessGroupCreateRequest,
  AccessGroupUpdateRequest,
  AccessGroupDeleteRequest,
  SetUserAccessGroupsRequest,
  SetUserAccessGroupsResponse,
  BillingAdjustRequest,
  BillingNoticeResponse,
  BillingPaymentNoticeRequest,
  BillingSettings,
  BillingSettingsUpdateRequest,
  BillingTopupRequest,
  MyBillingResponse,
  MyUsageResponse,
  ApproveRegistrationRequest,
  ApproveRegistrationResponse,
  AuditListResponse,
  AvailabilityResponse,
  AvailabilityHistory,
  CascadeOverviewResponse,
  CascadeSwitchRequest,
  CascadeSwitchResponse,
  CreateProfileRequest,
  CreateProfileResponse,
  DiagnosticsStatusResponse,
  HealthMatrixResponse,
  HealthRecheck,
  LoginRequest,
  MCPAction,
  MCPActionListResponse,
  MCPAdminOverview,
  MCPAdminRevokeResponse,
  MCPActionStatus,
  MCPTokenCreatedResponse,
  MCPTokenListResponse,
  MeResponse,
  MyRegistrationResponse,
  Node,
  NodeCapabilitiesUpdateRequest,
  NodeDiagnosticsResponse,
  NodeHealthResponse,
  NodeListResponse,
  NodeUpdateRequest,
  NotificationListResponse,
  Operation,
  OperationAcceptedResponse,
  OperationListResponse,
  Passkey,
  PasskeyListResponse,
  PasskeyOptionsResponse,
  PasskeyRegisterVerifyRequest,
  PasskeyVerifyRequest,
  PasswordForgotResponse,
  PasswordResetResponse,
  Profile,
  ProfileListResponse,
  ProfileMutationRequest,
  Protocol,
  RecordVisitResponse,
  RecoveryCodeResponse,
  RegisterRequest,
  RegisterResponse,
  RegistrationListResponse,
  RegistrationRequest,
  RejectRegistrationRequest,
  RevokeSessionsResponse,
  SecretResponse,
  SessionResponse,
  StepUpOtpResponse,
  StepUpOtpStatusResponse,
  StepUpRequest,
  StepUpResponse,
  TelegramBotLoginExchangeResponse,
  TelegramBotLoginStartResponse,
  TelegramDeepLinkResponse,
  TelegramLinkCodeResponse,
  TelegramLinkResponse,
  UserListResponse,
  AvailabilityNotificationsSettings,
} from './types';

export type Channel = 'telegram_bot' | 'admin';

export class Api {
  constructor(private readonly http: HttpClient) {}

  // ---- Auth / onboarding ----
  register(body: RegisterRequest): Promise<RegisterResponse> {
    return this.http.request<RegisterResponse>('/v1/auth/register', { method: 'POST', auth: false, body }).then((r) => r.data);
  }

  login(body: LoginRequest): Promise<SessionResponse> {
    return this.http.request<SessionResponse>('/v1/auth/login', { method: 'POST', auth: false, body }).then((r) => r.data);
  }

  logout(): Promise<void> {
    return this.http
      .request<void>('/v1/auth/logout', { method: 'POST', auth: true, csrf: true, idempotency: false })
      .then(() => undefined);
  }

  stepUp(body: StepUpRequest): Promise<StepUpResponse> {
    return this.http.request<StepUpResponse>('/v1/auth/step-up', { method: 'POST', body, idempotency: false }).then((r) => r.data);
  }

  requestStepUpOtp(summary?: string): Promise<StepUpOtpResponse> {
    return this.http
      .request<StepUpOtpResponse>('/v1/auth/step-up/otp', {
        method: 'POST',
        body: summary ? { summary } : {},
        idempotency: false,
      })
      .then((r) => r.data);
  }

  getStepUpOtpStatus(challengeId: string): Promise<StepUpOtpStatusResponse> {
    return this.http
      .request<StepUpOtpStatusResponse>(`/v1/auth/step-up/otp/${encodeURIComponent(challengeId)}`, {
        method: 'GET',
        idempotency: false,
      })
      .then((r) => r.data);
  }

  cancelStepUpOtp(challengeId: string): Promise<void> {
    return this.http
      .request<void>(`/v1/auth/step-up/otp/${encodeURIComponent(challengeId)}`, {
        method: 'DELETE',
        idempotency: false,
      })
      .then(() => undefined);
  }

  requestPasswordRecovery(login: string, channel: Channel): Promise<PasswordForgotResponse> {
    return this.http
      .request<PasswordForgotResponse>('/v1/auth/password/forgot', {
        method: 'POST',
        auth: false,
        body: { login, channel },
      })
      .then((r) => r.data);
  }

  resetPassword(login: string, code: string, new_password: string): Promise<PasswordResetResponse> {
    return this.http
      .request<PasswordResetResponse>('/v1/auth/password/reset', {
        method: 'POST',
        auth: false,
        body: { login, code, new_password },
      })
      .then((r) => r.data);
  }

  // ---- Passkeys ----
  passkeyLoginOptions(login?: string): Promise<PasskeyOptionsResponse> {
    return this.http
      .request<PasskeyOptionsResponse>('/v1/auth/passkey/login/options', {
        method: 'POST',
        auth: false,
        body: login ? { login } : {},
      })
      .then((r) => r.data);
  }

  passkeyLoginVerify(body: PasskeyVerifyRequest): Promise<SessionResponse> {
    return this.http
      .request<SessionResponse>('/v1/auth/passkey/login/verify', { method: 'POST', auth: false, body })
      .then((r) => r.data);
  }

  passkeyRegisterOptions(label?: string): Promise<PasskeyOptionsResponse> {
    return this.http
      .request<PasskeyOptionsResponse>('/v1/auth/passkey/register/options', {
        method: 'POST',
        body: label ? { label } : {},
      })
      .then((r) => r.data);
  }

  passkeyRegisterVerify(body: PasskeyRegisterVerifyRequest): Promise<Passkey> {
    return this.http
      .request<Passkey>('/v1/auth/passkey/register/verify', { method: 'POST', body })
      .then((r) => r.data);
  }

  listMyPasskeys(): Promise<PasskeyListResponse> {
    return this.http.request<PasskeyListResponse>('/v1/me/passkeys').then((r) => r.data);
  }

  deleteMyPasskey(passkeyId: string): Promise<void> {
    return this.http
      .request<void>(`/v1/me/passkeys/${encodeURIComponent(passkeyId)}`, { method: 'DELETE' })
      .then(() => undefined);
  }

  // ---- Telegram ----
  telegramInitData(initData: string): Promise<SessionResponse> {
    return this.http
      .request<SessionResponse>('/v1/auth/telegram/initdata', {
        method: 'POST',
        auth: false,
        body: { init_data: initData },
      })
      .then((r) => r.data);
  }

  telegramLink(initData: string, code: string): Promise<TelegramLinkResponse> {
    return this.http
      .request<TelegramLinkResponse>('/v1/auth/telegram/link', {
        method: 'POST',
        auth: false,
        body: { init_data: initData, code },
      })
      .then((r) => r.data);
  }

  createTelegramLinkCode(): Promise<HttpResponse<TelegramLinkCodeResponse>> {
    return this.http.request<TelegramLinkCodeResponse>('/v1/me/telegram/link-code', {
      method: 'POST',
      idempotency: false,
    });
  }

  createTelegramDeepLink(): Promise<TelegramDeepLinkResponse> {
    return this.http
      .request<TelegramDeepLinkResponse>('/v1/me/telegram/link-token', { method: 'POST', idempotency: false })
      .then((r) => r.data);
  }

  telegramBotLoginStart(): Promise<TelegramBotLoginStartResponse> {
    return this.http
      .request<TelegramBotLoginStartResponse>('/v1/auth/telegram/bot/start', { method: 'POST', auth: false, idempotency: false })
      .then((r) => r.data);
  }

  telegramBotLoginExchange(pollToken: string): Promise<TelegramBotLoginExchangeResponse> {
    return this.http
      .request<TelegramBotLoginExchangeResponse>('/v1/auth/telegram/bot/exchange', {
        method: 'POST',
        auth: false,
        idempotency: false,
        body: { poll_token: pollToken },
      })
      .then((r) => r.data);
  }

  unlinkTelegram(): Promise<void> {
    return this.http
      .request<void>('/v1/me/telegram', { method: 'DELETE', idempotency: true })
      .then(() => undefined);
  }

  getAvailabilityNotifications(): Promise<AvailabilityNotificationsSettings> {
    return this.http
      .request<AvailabilityNotificationsSettings>('/v1/me/availability-notifications')
      .then((r) => r.data);
  }

  updateAvailabilityNotifications(enabled: boolean): Promise<AvailabilityNotificationsSettings> {
    return this.http
      .request<AvailabilityNotificationsSettings>('/v1/me/availability-notifications', {
        method: 'PATCH',
        body: { enabled },
        idempotency: false,
      })
      .then((r) => r.data);
  }

  // ---- Account ----
  getMe(): Promise<MeResponse> {
    return this.http.request<MeResponse>('/v1/me').then((r) => r.data);
  }

  getMyRegistration(): Promise<MyRegistrationResponse> {
    return this.http.request<MyRegistrationResponse>('/v1/me/registration').then((r) => r.data);
  }

  getMyNotifications(): Promise<NotificationListResponse> {
    return this.http.request<NotificationListResponse>('/v1/me/notifications').then((r) => r.data);
  }

  getAdminNotifications(): Promise<AdminNotificationsResponse> {
    return this.http.request<AdminNotificationsResponse>('/v1/admin/notifications').then((r) => r.data);
  }

  // ---- MCP agents ----
  listMcpTokens(): Promise<MCPTokenListResponse> {
    return this.http.request<MCPTokenListResponse>('/v1/me/mcp/tokens').then((r) => r.data);
  }

  createMcpToken(name: string): Promise<MCPTokenCreatedResponse> {
    return this.http
      .request<MCPTokenCreatedResponse>('/v1/me/mcp/tokens', { method: 'POST', body: { name }, idempotency: false })
      .then((r) => r.data);
  }

  revokeMcpToken(tokenId: string): Promise<void> {
    return this.http
      .request<void>(`/v1/me/mcp/tokens/${encodeURIComponent(tokenId)}`, { method: 'DELETE', idempotency: false })
      .then(() => undefined);
  }

  listMcpActions(status?: MCPActionStatus): Promise<MCPActionListResponse> {
    return this.http.request<MCPActionListResponse>('/v1/me/mcp/actions', { query: { status } }).then((r) => r.data);
  }

  approveMcpAction(actionId: string): Promise<MCPAction> {
    return this.http
      .request<MCPAction>(`/v1/me/mcp/actions/${encodeURIComponent(actionId)}/approve`, {
        method: 'POST',
        idempotency: false,
      })
      .then((r) => r.data);
  }

  rejectMcpAction(actionId: string): Promise<MCPAction> {
    return this.http
      .request<MCPAction>(`/v1/me/mcp/actions/${encodeURIComponent(actionId)}/reject`, {
        method: 'POST',
        idempotency: false,
      })
      .then((r) => r.data);
  }

  /** Отмечает первый вход в веб-кабинет или TMA; повторные вызовы идемпотентны. */
  recordVisit(surface: 'cabinet' | 'tma'): Promise<RecordVisitResponse> {
    return this.http
      .request<RecordVisitResponse>('/v1/me/visits', { method: 'POST', auth: true, body: { surface }, idempotency: false })
      .then((r) => r.data);
  }

  // ---- Availability / profiles ----
  getAvailabilityHistory(days: 1 | 7 | 30, signal?: AbortSignal): Promise<AvailabilityHistory> {
    return this.http.request<AvailabilityHistory>(`/v1/availability/history?days=${days}`, { signal }).then((r) => r.data);
  }

  getAvailability(signal?: AbortSignal): Promise<AvailabilityResponse> {
    return this.http.request<AvailabilityResponse>('/v1/availability', { signal }).then((r) => r.data);
  }

  getPublicTopology(signal?: AbortSignal): Promise<AvailabilityResponse> {
    return this.http.request<AvailabilityResponse>('/v1/public/topology', { signal, auth: false }).then((r) => r.data);
  }

  listProfiles(
    params: { cursor?: string; limit?: number; protocol?: Protocol; route?: string; status?: string } = {},
  ): Promise<ProfileListResponse> {
    return this.http.request<ProfileListResponse>('/v1/profiles', { query: params }).then((r) => r.data);
  }

  createProfile(body: CreateProfileRequest): Promise<CreateProfileResponse> {
    return this.http
      .request<CreateProfileResponse>('/v1/profiles', { method: 'POST', body, idempotency: true })
      .then((r) => r.data);
  }

  getProfile(profileId: string): Promise<Profile> {
    return this.http.request<Profile>(`/v1/profiles/${encodeURIComponent(profileId)}`).then((r) => r.data);
  }

  rotateProfile(profileId: string, body: ProfileMutationRequest): Promise<OperationAcceptedResponse> {
    return this.http
      .request<OperationAcceptedResponse>(`/v1/profiles/${encodeURIComponent(profileId)}/rotate`, {
        method: 'POST',
        body,
        idempotency: true,
      })
      .then((r) => r.data);
  }

  revokeProfile(profileId: string, body: ProfileMutationRequest): Promise<OperationAcceptedResponse> {
    return this.http
      .request<OperationAcceptedResponse>(`/v1/profiles/${encodeURIComponent(profileId)}/revoke`, {
        method: 'POST',
        body,
        idempotency: true,
      })
      .then((r) => r.data);
  }

  /**
   * Секрет запрашивается ТОЛЬКО через POST без тела: он не попадает в URL, логи и историю.
   * Возвращаем заголовки, чтобы UI/тесты могли проверить `Cache-Control: no-store`.
   */
  getProfileSecret(profileId: string): Promise<HttpResponse<SecretResponse>> {
    return this.http.request<SecretResponse>(`/v1/profiles/${encodeURIComponent(profileId)}/secret`, {
      method: 'POST',
      idempotency: false,
    });
  }

  getOperation(operationId: string): Promise<Operation> {
    return this.http.request<Operation>(`/v1/operations/${encodeURIComponent(operationId)}`).then((r) => r.data);
  }

  // ---- Admin: registrations ----
  adminListRegistrations(params: { cursor?: string; limit?: number; status?: string; q?: string } = {}): Promise<RegistrationListResponse> {
    return this.http.request<RegistrationListResponse>('/v1/admin/registrations', { query: params }).then((r) => r.data);
  }

  adminApproveRegistration(registrationId: string, body: ApproveRegistrationRequest): Promise<ApproveRegistrationResponse> {
    return this.http
      .request<ApproveRegistrationResponse>(
        `/v1/admin/registrations/${encodeURIComponent(registrationId)}/approve`,
        { method: 'POST', body, idempotency: true },
      )
      .then((r) => r.data);
  }

  adminRetryBootstrap(registrationId: string, body: AdminConfirmRequest): Promise<ApproveRegistrationResponse> {
    return this.http
      .request<ApproveRegistrationResponse>(
        `/v1/admin/registrations/${encodeURIComponent(registrationId)}/bootstrap`,
        { method: 'POST', body, idempotency: true },
      )
      .then((r) => r.data);
  }

  adminRejectRegistration(registrationId: string, body: RejectRegistrationRequest): Promise<RegistrationRequest> {
    return this.http
      .request<RegistrationRequest>(
        `/v1/admin/registrations/${encodeURIComponent(registrationId)}/reject`,
        { method: 'POST', body, idempotency: true },
      )
      .then((r) => r.data);
  }

  // ---- Admin: users ----
  adminListUsers(params: { cursor?: string; limit?: number; role?: string; status?: string; q?: string } = {}): Promise<UserListResponse> {
    return this.http.request<UserListResponse>('/v1/admin/users', { query: params }).then((r) => r.data);
  }

  adminListGroups(): Promise<AccessGroupListResponse> {
    return this.http.request<AccessGroupListResponse>('/v1/admin/groups').then((r) => r.data);
  }

  adminCreateGroup(body: AccessGroupCreateRequest): Promise<AccessGroup> {
    return this.http.request<AccessGroup>('/v1/admin/groups', { method: 'POST', body, idempotency: true }).then((r) => r.data);
  }

  adminUpdateGroup(groupId: string, body: AccessGroupUpdateRequest): Promise<AccessGroup> {
    return this.http
      .request<AccessGroup>(`/v1/admin/groups/${encodeURIComponent(groupId)}`, { method: 'PATCH', body, idempotency: true })
      .then((r) => r.data);
  }

  adminDeleteGroup(groupId: string, body: AccessGroupDeleteRequest): Promise<{ deleted: boolean; group_id: string }> {
    return this.http
      .request<{ deleted: boolean; group_id: string }>(`/v1/admin/groups/${encodeURIComponent(groupId)}`, {
        method: 'DELETE',
        body,
        idempotency: true,
      })
      .then((r) => r.data);
  }

  adminSetUserGroups(userId: string, body: SetUserAccessGroupsRequest): Promise<SetUserAccessGroupsResponse> {
    return this.http
      .request<SetUserAccessGroupsResponse>(`/v1/admin/users/${encodeURIComponent(userId)}/groups`, {
        method: 'PUT',
        body,
        idempotency: true,
      })
      .then((r) => r.data);
  }

  adminGetUser(userId: string): Promise<AdminUser> {
    return this.http.request<AdminUser>(`/v1/admin/users/${encodeURIComponent(userId)}`).then((r) => r.data);
  }

  adminUpdateUser(userId: string, body: AdminUserUpdateRequest): Promise<AdminUser> {
    return this.http
      .request<AdminUser>(`/v1/admin/users/${encodeURIComponent(userId)}`, {
        method: 'PATCH',
        body,
        idempotency: true,
      })
      .then((r) => r.data);
  }

  adminIssueRecoveryCode(userId: string, body: AdminConfirmRequest): Promise<HttpResponse<RecoveryCodeResponse>> {
    return this.http.request<RecoveryCodeResponse>(
      `/v1/admin/users/${encodeURIComponent(userId)}/reset-code`,
      { method: 'POST', body, idempotency: true },
    );
  }

  adminRevokeUserSessions(userId: string, body: AdminConfirmRequest): Promise<RevokeSessionsResponse> {
    return this.http
      .request<RevokeSessionsResponse>(`/v1/admin/users/${encodeURIComponent(userId)}/revoke-sessions`, {
        method: 'POST',
        body,
        idempotency: true,
      })
      .then((r) => r.data);
  }

  // ---- Billing «Лимит» (Ł / LMT) ----
  getMyBilling(): Promise<MyBillingResponse> {
    return this.http.request<MyBillingResponse>('/v1/me/billing').then((r) => r.data);
  }

  getMyUsage(): Promise<MyUsageResponse> {
    return this.http.request<MyUsageResponse>('/v1/me/usage').then((r) => r.data);
  }

  createMyBillingPaymentNotice(body: BillingPaymentNoticeRequest): Promise<BillingNoticeResponse> {
    return this.http
      .request<BillingNoticeResponse>('/v1/me/billing/payment-notices', { method: 'POST', body, idempotency: true })
      .then((r) => r.data);
  }

  adminBillingOverview(): Promise<AdminBillingOverview> {
    return this.http.request<AdminBillingOverview>('/v1/admin/billing/overview').then((r) => r.data);
  }

  adminUpdateBillingSettings(body: BillingSettingsUpdateRequest): Promise<BillingSettings> {
    return this.http
      .request<BillingSettings>('/v1/admin/billing/settings', { method: 'PUT', body, idempotency: true })
      .then((r) => r.data);
  }

  adminBillingTopup(userId: string, body: BillingTopupRequest): Promise<Record<string, unknown>> {
    return this.http
      .request<Record<string, unknown>>(`/v1/admin/billing/users/${encodeURIComponent(userId)}/topup`, {
        method: 'POST',
        body,
        idempotency: true,
      })
      .then((r) => r.data);
  }

  adminBillingAdjust(userId: string, body: BillingAdjustRequest): Promise<Record<string, unknown>> {
    return this.http
      .request<Record<string, unknown>>(`/v1/admin/billing/users/${encodeURIComponent(userId)}/adjust`, {
        method: 'POST',
        body,
        idempotency: true,
      })
      .then((r) => r.data);
  }

  adminBillingNoticeConfirm(noticeId: string, body: AdminConfirmRequest): Promise<Record<string, unknown>> {
    return this.http
      .request<Record<string, unknown>>(`/v1/admin/billing/notices/${encodeURIComponent(noticeId)}/confirm`, {
        method: 'POST',
        body,
        idempotency: true,
      })
      .then((r) => r.data);
  }

  adminBillingNoticeDismiss(noticeId: string, body: AdminConfirmRequest): Promise<Record<string, unknown>> {
    return this.http
      .request<Record<string, unknown>>(`/v1/admin/billing/notices/${encodeURIComponent(noticeId)}/dismiss`, {
        method: 'POST',
        body,
        idempotency: true,
      })
      .then((r) => r.data);
  }

  // ---- Admin: profiles / nodes / cascades ----
  adminListProfiles(params: { cursor?: string; limit?: number; user_id?: string; status?: string; protocol?: string } = {}): Promise<AdminProfileListResponse> {
    return this.http.request<AdminProfileListResponse>('/v1/admin/profiles', { query: params }).then((r) => r.data);
  }

  adminListNodes(params: { cursor?: string; limit?: number; q?: string } = {}): Promise<NodeListResponse> {
    return this.http.request<NodeListResponse>('/v1/admin/nodes', { query: params }).then((r) => r.data);
  }

  adminGetNode(nodeId: string): Promise<Node> {
    return this.http.request<Node>(`/v1/admin/nodes/${encodeURIComponent(nodeId)}`).then((r) => r.data);
  }

  adminListHealth(): Promise<HealthMatrixResponse> {
    return this.http.request<HealthMatrixResponse>('/v1/admin/health').then((r) => r.data);
  }

  adminGetNodeHealth(nodeId: string, days: 1 | 7 | 30 = 1): Promise<NodeHealthResponse> {
    return this.http.request<NodeHealthResponse>(`/v1/admin/nodes/${encodeURIComponent(nodeId)}/health`, {
      query: { days },
    }).then((r) => r.data);
  }

  adminRecheckNodeHealth(nodeId: string): Promise<HealthRecheck> {
    return this.http.request<HealthRecheck>(`/v1/admin/nodes/${encodeURIComponent(nodeId)}/health/recheck`, {
      method: 'POST',
      idempotency: false,
    }).then((r) => r.data);
  }

  adminGetNodeDiagnostics(nodeId: string): Promise<NodeDiagnosticsResponse> {
    return this.http
      .request<NodeDiagnosticsResponse>(`/v1/admin/nodes/${encodeURIComponent(nodeId)}/diagnostics`, { idempotency: false })
      .then((r) => r.data);
  }

  adminRecheckNodeDiagnostics(nodeId: string): Promise<NodeDiagnosticsResponse> {
    return this.http
      .request<NodeDiagnosticsResponse>(`/v1/admin/nodes/${encodeURIComponent(nodeId)}/diagnostics/recheck`, {
        method: 'POST',
        idempotency: false,
      })
      .then((r) => r.data);
  }

  adminGetDiagnosticsStatus(): Promise<DiagnosticsStatusResponse> {
    return this.http
      .request<DiagnosticsStatusResponse>('/v1/admin/diagnostics', { idempotency: false })
      .then((r) => r.data);
  }

  adminUpdateNode(nodeId: string, body: NodeUpdateRequest): Promise<Node> {
    return this.http
      .request<Node>(`/v1/admin/nodes/${encodeURIComponent(nodeId)}`, {
        method: 'PATCH',
        body,
        idempotency: true,
      })
      .then((r) => r.data);
  }

  adminPutNodeCapabilities(nodeId: string, body: NodeCapabilitiesUpdateRequest): Promise<Node> {
    return this.http
      .request<Node>(`/v1/admin/nodes/${encodeURIComponent(nodeId)}/capabilities`, {
        method: 'PUT',
        body,
        idempotency: true,
      })
      .then((r) => r.data);
  }

  adminGetCascades(): Promise<CascadeOverviewResponse> {
    return this.http.request<CascadeOverviewResponse>('/v1/admin/cascades').then((r) => r.data);
  }

  adminSwitchCascadeExit(protocol: Protocol, body: CascadeSwitchRequest): Promise<CascadeSwitchResponse> {
    return this.http
      .request<CascadeSwitchResponse>(`/v1/admin/cascades/${encodeURIComponent(protocol)}/switch`, {
        method: 'POST',
        body,
        idempotency: true,
      })
      .then((r) => r.data);
  }

  adminListOperations(params: { cursor?: string; limit?: number; status?: string; user_id?: string; type?: string; q?: string } = {}): Promise<OperationListResponse> {
    return this.http.request<OperationListResponse>('/v1/admin/operations', { query: params }).then((r) => r.data);
  }

  adminListAudit(params: { cursor?: string; limit?: number; actor_id?: string; action?: string; q?: string } = {}): Promise<AuditListResponse> {
    return this.http.request<AuditListResponse>('/v1/admin/audit', { query: params }).then((r) => r.data);
  }

  // ---- Admin: MCP ----
  adminMcpOverview(): Promise<MCPAdminOverview> {
    return this.http.request<MCPAdminOverview>('/v1/admin/mcp/overview').then((r) => r.data);
  }

  adminRevokeMcpToken(tokenId: string, body: AdminConfirmRequest): Promise<MCPAdminRevokeResponse> {
    return this.http
      .request<MCPAdminRevokeResponse>(`/v1/admin/mcp/tokens/${encodeURIComponent(tokenId)}/revoke`, {
        method: 'POST',
        body,
        idempotency: true,
      })
      .then((r) => r.data);
  }
}
