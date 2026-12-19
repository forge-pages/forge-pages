// Mirrors libs/apitypes/viewer.go. JSON field names are authoritative there.

export type ViewerMode = 'public' | 'password' | 'private';

export interface ViewerIdentity {
  forge: string;
  forge_type: string;
  username: string;
}

export interface ViewerForge {
  host: string;
  type: string;
  name: string;
}

export interface ViewerSession {
  csrf_token: string;
  identities?: ViewerIdentity[];
}

export interface ViewerTransaction {
  host: string;
  mode: ViewerMode;
  forge?: ViewerForge;
  login_available?: boolean;
  signed_in_as?: ViewerIdentity;
  password_granted?: boolean;
  auto_continue?: boolean;
  expires_at: string;
}

export interface ViewerRedirect {
  redirect_url: string;
}

export interface ViewerOAuthStart {
  authorize_url: string;
}

export interface ViewerLogoutInfo {
  host: string;
  mode: ViewerMode;
  return_url: string;
}

export type ViewerLogoutScope = 'policy' | 'all';

/** The `error.code` values of the viewer API that the UI distinguishes. */
export type ViewerErrorCode =
  | 'transaction_not_found'
  | 'transaction_browser_mismatch'
  | 'csrf_failed'
  | 'password_required'
  | 'invalid_password'
  | 'too_many_attempts'
  | 'login_required'
  | 'forge_login_expired'
  | 'access_denied'
  | 'forge_unavailable'
  | 'viewer_login_unavailable'
  | 'logout_ticket_not_found'
  | 'mode_changed'
  | 'network_error'
  | (string & {});
