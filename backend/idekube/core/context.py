from contextvars import ContextVar

# Address of the client that issued the request being handled, for audit records.
client_ip: ContextVar[str] = ContextVar("client_ip", default="")
