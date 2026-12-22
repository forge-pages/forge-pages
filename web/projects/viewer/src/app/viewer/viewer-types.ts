import type { Wire } from '@shared/api/client';
export type ViewerSession = Wire['ViewerSession'];
export type ViewerTransaction = Wire['ViewerTransaction'];
export type ViewerRedirect = Wire['ViewerRedirect'];
export type ViewerOAuthStart = Wire['ViewerOAuthStart'];
export type ViewerLogoutInfo = Wire['ViewerLogoutInfo'];
export type ViewerLogoutScope = 'policy' | 'all';

/** The server's `error.code` values, and what this app reports when an answer has none or never came. */
export type ViewerErrorCode = Wire['ErrorCode'] | 'network_error' | `http_${number}`;
