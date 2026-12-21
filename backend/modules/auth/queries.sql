-- name: CreateDeviceAuthorization :exec
INSERT INTO device_authorizations (
    digest, user_code, name, scopes, expires_in_days, client_ip, expires_at
) VALUES (
    @digest, @user_code, @name, @scopes, @expires_in_days, @client_ip, @expires_at
);

-- name: GetPendingDeviceByUserCode :one
SELECT * FROM device_authorizations
WHERE user_code = @user_code AND status = 'pending' AND expires_at > now();

-- name: LockPendingDeviceByUserCode :one
SELECT * FROM device_authorizations
WHERE user_code = @user_code AND status = 'pending' AND expires_at > now()
FOR UPDATE;

-- name: ApproveDeviceAuthorization :execrows
UPDATE device_authorizations
SET status = 'approved',
    sealed_outcome = @sealed_outcome,
    expires_at = least(expires_at, now() + make_interval(secs => @outcome_ttl_s::int))
WHERE digest = @digest AND status = 'pending' AND expires_at > now();

-- name: DenyDeviceAuthorization :one
UPDATE device_authorizations
SET status = 'denied',
    sealed_outcome = NULL,
    expires_at = least(expires_at, now() + make_interval(secs => @outcome_ttl_s::int))
WHERE user_code = @user_code AND status = 'pending' AND expires_at > now()
RETURNING digest;

-- name: LockDeviceByDigest :one
SELECT * FROM device_authorizations
WHERE digest = @digest
FOR UPDATE;

-- name: ConsumeDeviceAuthorization :execrows
UPDATE device_authorizations
SET status = 'consumed',
    sealed_outcome = NULL
WHERE digest = @digest AND status = 'approved' AND expires_at > now();

-- name: PruneDeviceAuthorizations :execrows
DELETE FROM device_authorizations
WHERE expires_at <= now() OR status = 'consumed';

-- name: CreatePasswordResetToken :exec
INSERT INTO password_reset_tokens (digest, user_id, credentials_version, expires_at)
VALUES (@digest, @user_id, @credentials_version, @expires_at);

-- name: ConsumePasswordResetToken :one
DELETE FROM password_reset_tokens
WHERE digest = @digest AND expires_at > now()
RETURNING user_id, credentials_version;

-- name: PrunePasswordResetTokens :execrows
DELETE FROM password_reset_tokens
WHERE expires_at <= now();
