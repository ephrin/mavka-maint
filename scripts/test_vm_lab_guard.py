"""Guard unit tests; fake observations only, no VM or host mutations."""
import contextlib
import json
import os
import pathlib
import stat
import subprocess
import types
import unittest
from unittest.mock import patch

from vm_lab_guard import require_guest


class GuardTests(unittest.TestCase):
    def setUp(self):
        self.stack = contextlib.ExitStack()
        self.addCleanup(self.stack.close)
        self.contract = {'schema': 1, 'vm_id': '11111111-1111-4111-8111-111111111111',
                         'run_id': 'a' * 32}
        self.model = 'VirtualMac2,1'
        self.groups = 'staff'
        self.interfaces = 'lo0 gif0 stf0'
        self.gui = True
        self.uid = 501
        self.flags = os.ST_RDONLY
        self.stack.enter_context(patch.dict(os.environ, {
            'MAVKA_VM_ID': self.contract['vm_id'],
            'MAVKA_VM_RUN_ID': self.contract['run_id']}, clear=True))
        self.stack.enter_context(patch('os.getuid', side_effect=lambda: self.uid))
        self.stack.enter_context(patch.object(pathlib.Path, 'home', return_value=pathlib.Path('/Users/mavkalab')))
        self.stack.enter_context(patch('os.statvfs', side_effect=lambda p: types.SimpleNamespace(f_flag=self.flags)))
        self.stack.enter_context(patch.object(pathlib.Path, 'lstat', return_value=types.SimpleNamespace(st_mode=stat.S_IFREG | 0o600, st_size=256)))
        self.stack.enter_context(patch.object(pathlib.Path, 'read_text', side_effect=lambda: json.dumps(self.contract)))
        self.stack.enter_context(patch('subprocess.run', side_effect=self.observe))

    def observe(self, argv, **kwargs):
        self.assertEqual(kwargs['timeout'], 8)
        observations = {
            ('/usr/sbin/sysctl', '-n', 'hw.model'): self.model,
            ('/usr/bin/id', '-Gn'): self.groups,
            ('/sbin/ifconfig', '-l'): self.interfaces,
        }
        if argv[0] == '/bin/launchctl':
            if not self.gui:
                raise subprocess.CalledProcessError(1, argv)
            output = 'gui session'
        else:
            output = observations[argv]
        return types.SimpleNamespace(stdout=output)

    def refused(self):
        with self.assertRaisesRegex(SystemExit, 'refused before mutation'):
            require_guest()

    def test_complete_guest_contract(self):
        self.assertEqual(require_guest(), self.contract)

    def test_host_refused(self):
        self.model = 'Mac16,8'
        self.refused()

    def test_root_refused(self):
        self.uid = 0
        self.refused()

    def test_model_controller_refused(self):
        os.environ['MAVKA_COMPONENT'] = 'model'
        self.refused()

    def test_administrator_refused(self):
        self.groups = 'staff admin'
        self.refused()

    def test_network_adapter_refused(self):
        self.interfaces += ' en0'
        self.refused()

    def test_no_gui_session_refused(self):
        self.gui = False
        self.refused()

    def test_writable_input_refused(self):
        self.flags = 0
        self.refused()

    def test_missing_nonce_refused(self):
        del os.environ['MAVKA_VM_RUN_ID']
        self.refused()

    def test_wrong_identity_refused(self):
        os.environ['MAVKA_VM_ID'] = '22222222-2222-4222-8222-222222222222'
        self.refused()


if __name__ == '__main__':
    unittest.main()
