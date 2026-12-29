"""Listener configuration shared by the inference workers."""
import os
from ipaddress import ip_address


def bind_host(default: str = "::") -> str:
    """Keep the gRPC wildcard by default. EdgeTTS supplies its IPv4 default."""
    host = os.environ.get("MYNAH_WORKER_BIND")
    if not host:
        return default
    try:
        # ip_address also accepts zone IDs, which aren't part of a bare IP.
        if "%" in host:
            raise ValueError
        return str(ip_address(host))
    except ValueError:
        raise ValueError("MYNAH_WORKER_BIND must be a bare IPv4 or IPv6 address") from None


def start_grpc(server, host: str, port: int, log, name: str) -> None:
    """Bind and start a worker, reporting the port gRPC actually assigned."""
    if ":" in host:
        host = f"[{host}]"
    bound_port = server.add_insecure_port(f"{host}:{port}")
    if not bound_port:
        raise RuntimeError(f"Failed to bind {name} to {host}:{port}")
    server.start()
    log.info("%s READY on %s:%d", name, host, bound_port)
