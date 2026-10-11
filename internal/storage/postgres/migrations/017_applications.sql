-- Applications: the grouping above a service.
--
-- A service is one deployable; an application is what a team ships and a
-- customer uses — the shop, the billing platform — and it is made of several
-- services. OpenTelemetry already has a name for it, service.namespace, and
-- discovery records it here as it arrives. An operator can override it, for
-- the SDKs that do not set one and the services that set the wrong one.
--
-- Two columns rather than one: the discovered value keeps moving with the
-- telemetry, the override does not, and an override cleared back to empty
-- falls back to what telemetry says rather than to nothing.
ALTER TABLE service_registry ADD COLUMN IF NOT EXISTS namespace TEXT NOT NULL DEFAULT '';
ALTER TABLE service_registry ADD COLUMN IF NOT EXISTS application TEXT NOT NULL DEFAULT '';
