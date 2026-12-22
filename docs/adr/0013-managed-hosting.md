# Manage installations outside the runtime

Callosum can provision independent [personal runtimes](0012-personal-runtimes.md) and delegate supervision to the operating system. Clients pair directly with a runtime by invitation. This avoids requiring a shared account database, gateway or management daemon.

Only provisioning operations that need administrative privileges may use them. The runtime runs unprivileged and need not know whether it was provisioned manually or by Callosum. [Standalone use](0001-deployment-parity.md) requires neither provisioning nor a running service.
