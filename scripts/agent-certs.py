#!/usr/bin/env python3
"""Issue and verify a dedicated AgeUI agent/backend mTLS certificate set."""

import argparse
import ipaddress
import os
from datetime import datetime, timedelta, timezone
from pathlib import Path
import re
import sys
import tempfile

try:
    from cryptography import x509
    from cryptography.exceptions import InvalidSignature, UnsupportedAlgorithm
    from cryptography.hazmat.primitives import hashes, serialization
    from cryptography.hazmat.primitives.asymmetric import rsa
    from cryptography.x509.oid import ExtendedKeyUsageOID as Usage
except ImportError:
    sys.exit("Install Python cryptography >= 40 (python3-cryptography).")

if not hasattr(x509.Certificate, "verify_directly_issued_by"):
    sys.exit("Python cryptography >= 40 is required.")

PEM = serialization.Encoding.PEM
ROLES = ("ca", "agent", "backend")
PURPOSE = {"agent": Usage.SERVER_AUTH, "backend": Usage.CLIENT_AUTH}


def dns(value):
    labels = value.split(".")
    if len(value) > 253 or not all(re.fullmatch(r"[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?", s)
                                   for s in labels):
        raise ValueError(f"invalid DNS name: {value!r}")
    return x509.DNSName(value)


def host(value):
    try:
        return x509.IPAddress(ipaddress.ip_address(value))
    except ValueError:
        return dns(value)


def load_key(path):
    key = serialization.load_pem_private_key(path.read_bytes(), password=None)
    if not isinstance(key, rsa.RSAPrivateKey) or key.key_size < 2048:
        raise ValueError(f"{path}: expected an unencrypted RSA key of at least 2048 bits")
    return key


def extension(cert, kind):
    return cert.extensions.get_extension_for_class(kind).value


def expiry(cert):
    if hasattr(cert, "not_valid_after_utc"):
        return cert.not_valid_after_utc
    return cert.not_valid_after.replace(tzinfo=timezone.utc)


def inspect(directory, renewing=False, renew_ca=False):
    keys, certs, names = {}, {}, {}
    now = datetime.now(timezone.utc)
    for role in ROLES:
        cert = x509.load_pem_x509_certificate((directory / f"{role}.crt").read_bytes())
        certs[role] = cert
        if renewing or role != "ca":
            key = load_key(directory / f"{role}.key")
            if key.public_key().public_numbers() != cert.public_key().public_numbers():
                raise ValueError(f"{role}.key does not match {role}.crt")
            keys[role] = key
        cert.verify_directly_issued_by(certs["ca"])
        # A broken CA can still authenticate its existing leaves by signature.
        # Rebuild its extensions only when explicitly requested.
        if role == "ca" and renew_ca:
            continue
        if role == "ca" and not extension(cert, x509.BasicConstraints).ca:
            raise ValueError("ca.crt is not a CA")
        if not renewing or role == "ca":
            start = (cert.not_valid_before_utc if hasattr(cert, "not_valid_before_utc")
                     else cert.not_valid_before.replace(tzinfo=timezone.utc))
            if not start <= now < expiry(cert):
                raise ValueError(f"{role}.crt is outside its validity period")
        if role == "ca":
            if not extension(cert, x509.KeyUsage).key_cert_sign:
                raise ValueError("CA cannot sign certificates")
            continue
        if any(isinstance(ext.value, x509.BasicConstraints) and ext.value.ca for ext in cert.extensions):
            raise ValueError(f"{role}.crt must not be a CA")
        if PURPOSE[role] not in extension(cert, x509.ExtendedKeyUsage):
            raise ValueError(f"invalid purpose for {role}.crt")
        names[role] = list(extension(cert, x509.SubjectAlternativeName))
        if not names[role]:
            raise ValueError(f"missing SAN for {role}")
        for item in names[role]:
            if isinstance(item, x509.DNSName):
                dns(item.value)
            elif role != "agent" or not isinstance(item, x509.IPAddress):
                raise ValueError(f"unsupported SAN for {role}")
    return keys, certs, names


def issue(role, keys, subject, issuer, end, names):
    ca = role == "ca"
    builder = (x509.CertificateBuilder().subject_name(subject).issuer_name(issuer)
               .serial_number(x509.random_serial_number()).public_key(keys[role].public_key())
               .not_valid_before(datetime.now(timezone.utc) - timedelta(minutes=5))
               .not_valid_after(end)
               .add_extension(x509.BasicConstraints(ca, 0 if ca else None), critical=True)
               .add_extension(x509.KeyUsage(digital_signature=not ca, content_commitment=False,
                                           key_encipherment=False, data_encipherment=False,
                                           key_agreement=False, key_cert_sign=ca, crl_sign=ca,
                                           encipher_only=False, decipher_only=False), critical=True)
               .add_extension(x509.SubjectKeyIdentifier.from_public_key(keys[role].public_key()), False)
               .add_extension(x509.AuthorityKeyIdentifier.from_issuer_public_key(keys["ca"].public_key()), False))
    if not ca:
        builder = (builder.add_extension(x509.SubjectAlternativeName(names[role]), False)
                   .add_extension(x509.ExtendedKeyUsage([PURPOSE[role]]), False))
    return builder.sign(keys["ca"], hashes.SHA256())


def generate(args):
    out = args.out.absolute()
    if out.exists() or out.is_symlink():
        raise ValueError(f"choose a new output directory: {out}")
    now = datetime.now(timezone.utc).replace(microsecond=0)
    if args.command == "init":
        names = {"agent": [host(v) for v in (args.host or ["localhost", "127.0.0.1"])],
                 "backend": [dns(args.client_name)]}
        subjects = {role: x509.Name([x509.NameAttribute(x509.NameOID.COMMON_NAME, name)])
                    for role, name in zip(ROLES, ("AgeUI Test CA", "AgeUI Agent", "AgeUI Backend"))}
        keys = {role: rsa.generate_private_key(65537, 3072 if role == "ca" else 2048)
                for role in ROLES}
        certs = {}
    else:
        keys, certs, names = inspect(args.source, renewing=True, renew_ca=args.renew_ca)
        subjects = {role: cert.subject for role, cert in certs.items()}
    if args.command == "init" or args.renew_ca:
        certs["ca"] = issue("ca", keys, subjects["ca"], subjects["ca"],
                            now + timedelta(days=args.ca_days or 365), names)
    end = now + timedelta(days=args.days)
    if end > expiry(certs["ca"]):
        raise ValueError("requested lifetime exceeds CA expiry; reduce --days or use --renew-ca")
    for role in PURPOSE:
        certs[role] = issue(role, keys, subjects[role], subjects["ca"], end, names)
    with tempfile.TemporaryDirectory(dir=out.parent) as temp:
        stage = Path(temp)
        for role in ROLES:
            (stage / f"{role}.key").write_bytes(keys[role].private_bytes(
                PEM, serialization.PrivateFormat.PKCS8, serialization.NoEncryption()))
            (stage / f"{role}.crt").write_bytes(certs[role].public_bytes(PEM))
        inspect(stage)
        stage.rename(out)
    print(f"Created {out}. Keep ca.key offline. Restart services after deployment.")
    return out


def main():
    os.umask(0o077)
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    init = commands.add_parser("init", help="create new keys and certificates")
    init.add_argument("--host", action="append", help="agent DNS or IP, repeatable (default localhost and 127.0.0.1)")
    init.add_argument("--client-name", default="ageui-backend", help="backend DNS SAN for agent --client-name")
    renew = commands.add_parser("renew", help="reissue with existing keys and SANs")
    renew.add_argument("--renew-ca", action="store_true", help="also rebuild the dedicated root CA")
    check = commands.add_parser("check", help="check the current set without writing")
    for cmd in (renew, check):
        cmd.add_argument("source", type=Path)
    for cmd in (init, renew):
        cmd.add_argument("out", type=Path, help="new directory under an existing private parent")
        cmd.add_argument("--days", type=int, default=90, help="leaf validity in days (default 90)")
        cmd.add_argument("--ca-days", type=int, help="new CA validity in days (default 365)")
    args = parser.parse_args()
    if args.command == "check":
        directory = args.source
    else:
        if not 1 <= args.days <= 3650 or (args.ca_days is not None and not 1 <= args.ca_days <= 3650):
            parser.error("validity must be 1 to 3650 days")
        if args.command == "renew" and args.ca_days and not args.renew_ca:
            parser.error("--ca-days requires --renew-ca")
        directory = generate(args)
    _, certs, names = inspect(directory)
    for role, cert in certs.items():
        sans = ", ".join(str(entry.value) for entry in names.get(role, []))
        print(f"{role}.crt OK until {expiry(cert).isoformat()} {sans}".rstrip())


if __name__ == "__main__":
    try:
        main()
    except x509.DuplicateExtension as error:
        sys.exit(f"Certificate error: {error}. For a duplicate in ca.crt use renew --renew-ca.")
    except (OSError, ValueError, TypeError, UnsupportedAlgorithm, x509.ExtensionNotFound,
            InvalidSignature) as error:
        sys.exit(f"Certificate error: {error or type(error).__name__}")
