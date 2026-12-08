"""Accidental-host-execution guard for mutating acceptance runners.

The host-verified VM configuration is the isolation boundary. This guard is not
attestation and does not defend against a malicious guest administrator.
"""
import json
import os
import pathlib
import stat
import subprocess
import uuid


def require_guest():
    def read(*argv):
        return subprocess.run(argv, check=True, capture_output=True, text=True,
                              timeout=8).stdout.strip()

    try:
        model = read('/usr/sbin/sysctl', '-n', 'hw.model')
        if not model.startswith('VirtualMac'):
            raise ValueError('requires an Apple Virtualization macOS guest')
        if os.getuid() == 0 or os.environ.get('MAVKA_COMPONENT') == 'model':
            raise ValueError('requires the unprivileged guest test controller')
        if pathlib.Path.home() != pathlib.Path('/Users/mavkalab'):
            raise ValueError('unexpected guest account')
        if 'admin' in read('/usr/bin/id', '-Gn').split():
            raise ValueError('guest test account must not be an administrator')
        interfaces = read('/sbin/ifconfig', '-l').split()
        if not interfaces or any(i not in ('lo0', 'gif0', 'stf0') for i in interfaces):
            raise ValueError('guest has an unexpected network interface')
        read('/bin/launchctl', 'print', 'gui/' + str(os.getuid()))
        volume = pathlib.Path('/Volumes/MAVKA_INPUT')
        if not os.statvfs(volume).f_flag & os.ST_RDONLY:
            raise ValueError('input disk must be mounted read-only')
        contract_path = volume / 'lab-contract.json'
        info = contract_path.lstat()
        if not stat.S_ISREG(info.st_mode) or info.st_size > 4096:
            raise ValueError('invalid lab contract file')
        contract = json.loads(contract_path.read_text())
        vm_id = str(uuid.UUID(contract.get('vm_id', ''))).upper()
        if contract.get('schema') != 1 or vm_id != os.environ.get('MAVKA_VM_ID'):
            raise ValueError('missing or mismatched lab identity')
        nonce = os.environ.get('MAVKA_VM_RUN_ID', '')
        if len(nonce) != 32 or nonce != contract.get('run_id'):
            raise ValueError('missing or mismatched controller run ID')
        return contract
    except (OSError, ValueError, KeyError, subprocess.SubprocessError) as error:
        raise SystemExit('VM-only evaluation refused before mutation: ' + str(error))


if __name__ == '__main__':
    print(json.dumps(require_guest(), sort_keys=True))
