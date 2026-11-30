# Security

Please report vulnerabilities privately to contact@voicemaildetector.com, with the version
(`voicemaildetector version`) and the steps to reproduce.

The connector keeps the API key in `/etc/voicemaildetector/config`, readable only by root and the
`voicemaildetector` service user. The socket that carries call audio is shared only with the
group Asterisk runs as. Audio leaves the host only to the API, over TLS.
