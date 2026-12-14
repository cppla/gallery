#!/usr/bin/env python3
"""Verify the checked-in Compose configuration with disposable volumes and credentials."""
import base64
import json
import os
from pathlib import Path
import secrets
import socket
import subprocess
import tempfile
import time
import urllib.error
import urllib.request
import uuid


def main():
    root=Path(__file__).resolve().parent.parent
    project='gallery-compose-smoke-'+uuid.uuid4().hex[:8]
    password=secrets.token_urlsafe(24)
    with socket.socket() as sock:
        sock.bind(('127.0.0.1',0))
        port=sock.getsockname()[1]
    env={k:v for k,v in os.environ.items() if not k.startswith('GALLERY_')}
    command=['docker','compose','--project-name',project,'--file',str(root/'compose.yaml')]
    with tempfile.TemporaryDirectory(prefix='gallery-compose-') as temporary:
        secret=Path(temporary)/'password'
        secret.write_text(password)
        secret.chmod(0o444)
        env.update(GALLERY_USERNAME='compose-admin',GALLERY_PASSWORD_FILE=str(secret),GALLERY_PORT=str(port))
        authorization='Basic '+base64.b64encode(('compose-admin:'+password).encode()).decode()
        def request(path,data=None):
            headers={'Authorization':authorization}
            if data is not None:
                headers['Content-Type']='application/json'
                data=json.dumps(data).encode()
            with urllib.request.urlopen(urllib.request.Request(f'http://127.0.0.1:{port}'+path,data=data,headers=headers),timeout=5) as response:
                return response.read()
        try:
            subprocess.run(command+['up','--detach','--no-build','--pull','never'],cwd=root,env=env,check=True,stdout=subprocess.DEVNULL)
            deadline=time.monotonic()+45
            while True:
                try:
                    if json.loads(request('/healthz')).get('status')=='ok':break
                except (OSError,urllib.error.URLError):pass
                if time.monotonic()>deadline:raise AssertionError('Compose service did not become healthy')
                time.sleep(.25)
            assert 'files' in json.loads(request('/api/files',{'dir':''})), 'Secret-backed login failed'
            result=json.loads(request('/api/new_file',{'items':[{'path':'','is_dir':True}],'name':'compose-fixture.txt'}))
            assert result.get('success'), 'Named data volume is not writable'
            settings=json.loads(request('/api/settings',{'load':True}))
            assert isinstance(settings.get('default'),dict), 'Mounted JSON config did not enable administration'
            container=subprocess.check_output(command+['ps','--quiet','gallery'],env=env,text=True).strip()
            info=json.loads(subprocess.check_output(['docker','inspect',container],text=True))[0]
            assert info['Config']['User']=='10001:10001'
            assert info['HostConfig']['ReadonlyRootfs'] is True
            assert 'ALL' in info['HostConfig']['CapDrop']
            assert len(info['NetworkSettings']['Ports']['8080/tcp'])==1
            assert info['NetworkSettings']['Ports']['8080/tcp'][0]['HostIp']=='127.0.0.1'
            print('PASS Compose secret login, named volume writes, mounted JSON config, non-root, read-only rootfs, dropped capabilities and loopback binding')
        except Exception:
            subprocess.run(command+['logs','--tail','20'],env=env,check=False)
            raise
        finally:
            # Only volumes created under this generated project name are removed.
            subprocess.run(command+['down','--volumes','--remove-orphans'],env=env,check=False,stdout=subprocess.DEVNULL)


if __name__=='__main__':
    main()
