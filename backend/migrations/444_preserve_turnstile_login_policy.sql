-- Preserve the challenge on sites that already enforce Turnstile at upgrade.
-- Existing explicit thresholds and installations without Turnstile are untouched.
INSERT INTO settings (key, value)
SELECT 'turnstile_login_exempt_threshold', '0'
WHERE EXISTS (SELECT 1 FROM settings WHERE key = 'turnstile_enabled' AND value = 'true')
ON CONFLICT (key) DO NOTHING;
