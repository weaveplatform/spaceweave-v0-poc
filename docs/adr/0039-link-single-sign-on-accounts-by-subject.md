# Link single sign-on accounts by subject, and roles to groups at each sign-in

People sign in through an OpenID Connect provider, such as Microsoft Entra
ID, with the authorization code flow, PKCE, a state and a nonce. The attempt
is kept server-side under the digest of a short-lived cookie's secret and is
used once, so a replayed or forged callback finds nothing. The provider is
reached outside any database transaction, and its ID token must be signed by
a key it publishes with an asymmetric algorithm, name it as issuer and this
server as audience, and carry this attempt's nonce.

An account is linked to the provider's subject, not its email address: an
address can be reassigned, a subject can't. Linking a provider's person to an
existing account by email, and making accounts for people the provider
vouches for, are each an administrator's choice per provider, off and on by
default respectively; a second subject asserting an already-linked address is
refused. This keeps a provider that lets anyone choose their address from
taking over accounts.

Roles a provider gives (its defaults, and its group mappings) are recorded
apart from roles an administrator gives, and worked out again at every
sign-in, so leaving a group takes its role away without touching roles given
by hand. The last active administrator keeps the role, and when the provider
leaves the groups out (Entra's overage) roles stay as they were rather than
all going. Real-time removal, between sign-ins, is SCIM's job (ADR 0019).

Google is the exception to trusting a provider's email. Anyone can make a
Google account with any address, and Google marks it verified, so a Google
provider's domains are checked against its `hd` claim, which only Workspace
and Cloud Identity organisations' accounts carry, and a Google provider that
makes or links accounts must name them. Google's ID token carries no groups,
so they are read at sign-in from the Cloud Identity Groups API, as a service
account given the Groups Admin role rather than through domain-wide
delegation; when that read fails, roles stay as they were, as for Entra's
overage.

Password sign-in can be turned off once a provider is on, except for
administrators, who keep a password so that whoever runs the server can get
back in when single sign-on breaks.
