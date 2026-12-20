# Recover progress without blindly replaying actions

Persist meaningful progress for durable runs, not arbitrary process state. Record intent before dispatching consequential actions and confirmation afterward. A crash between dispatch and confirmation leaves the outcome unknown, not failed.

For example, the recipient may already have the email. Retry automatically only when demonstrably safe, such as with a provider-enforced idempotency key still valid for that action. Otherwise reconcile with the provider or pause for human intervention. Apply this rule even when resumption is automatic.
