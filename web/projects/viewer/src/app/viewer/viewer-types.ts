import type { Wire } from '@shared/api/client';
export type ViewerIdentity = Wire['ViewerIdentity'];
export type ViewerSession = Wire['ViewerSession'];
export type ViewerTransaction = Wire['ViewerTransaction'];
export type ViewerRedirect = Wire['ViewerRedirect'];
export type ViewerOAuthStart = Wire['ViewerOAuthStart'];
export type ViewerLogoutInfo = Wire['ViewerLogoutInfo'];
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
