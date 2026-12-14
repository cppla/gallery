#!/usr/bin/env python3
"""Test one generated data bind, persistent private media cache and ephemeral state."""
import argparse
import hashlib
import json
import re
import runpy
import secrets
import socket
import subprocess
import tempfile
import time
import uuid
from pathlib import Path


def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--image',default='gallery:local')
    parser.add_argument('--report',type=Path)
    args=parser.parse_args()
    helpers=runpy.run_path(str(Path(__file__).resolve().parent/'test-deployment.py'))
    name='gallery-single-'+uuid.uuid4().hex[:10]
    password=secrets.token_urlsafe(24)
    checks=[]
    def check(label,condition):
        if not condition:raise AssertionError(label)
        checks.append(label);print('PASS '+label,flush=True)
    def docker(*parts):return subprocess.check_output(['docker',*parts],text=True).strip()
    def inside(command):return docker('exec',name,'sh','-c',command)
    def cache_snapshot():
        return inside('for f in /data/.cache/gallery/images/*.jpg /data/.cache/gallery/metadata/*.json; do '
                      'if [ -f "$f" ]; then stat -c "%n|%s|%y|%i" "$f"; sha256sum "$f"; fi; done')
    with socket.socket() as sock:
        sock.bind(('127.0.0.1',0));port=sock.getsockname()[1]
    with tempfile.TemporaryDirectory(prefix='gallery-single-') as folder:
        data=Path(folder)/'data';data.mkdir()
        fixture=['run','--rm','--user','0:0','--mount',f'type=bind,src={data},dst=/data','--entrypoint','sh',args.image,'-c']
        running=False
        try:
            check('image declares no implicit volumes',not json.loads(docker('image','inspect',args.image))[0]['Config'].get('Volumes'))
            docker(*fixture,'printf seed > /data/seed.txt; chown 33:33 /data /data/seed.txt; chmod 0755 /data; chmod 0644 /data/seed.txt')
            limit=20*1024**3
            environment={'GALLERY_STATE_DIR':'/tmp/gallery-state','GALLERY_USERNAME':'single-admin','GALLERY_PASSWORD':password,
                         'GALLERY_ALLOW_ALL':'true','GALLERY_ALLOW_SETTINGS':'false','GALLERY_UPLOAD_MAX_FILESIZE':str(limit),
                         'GALLERY_MAX_REQUEST_BYTES':str(limit),'GALLERY_UPLOAD_RESUME_MAX_BYTES':str(limit),
                         'GALLERY_MEDIA_MAX_FILESIZE':str(limit),'GALLERY_MEDIA_CONCURRENCY':'1','GALLERY_IMAGE_RESIZE_MEMORY_LIMIT':'4096'}
            command=['run','--detach','--name',name,'--user','33:33','--init','--cap-drop','ALL','--security-opt','no-new-privileges:true',
                     '--publish',f'127.0.0.1:{port}:8080','--mount',f'type=bind,src={data},dst=/data']
            for key,value in environment.items():command+=['-e',key+'='+value]
            suite=helpers['Suite'](f'http://127.0.0.1:{port}','single-admin',password)
            def start():
                nonlocal running
                docker(*command,args.image);running=True
                deadline=time.monotonic()+40
                while True:
                    try:
                        if suite.request('/healthz',auth=False)[0]==200:break
                    except OSError:pass
                    if time.monotonic()>deadline:raise AssertionError('Service did not become healthy')
                    time.sleep(.2)
            start()
            info=json.loads(docker('inspect',name))[0]
            check('container has exactly one data bind mount',len(info['Mounts'])==1 and info['Mounts'][0]['Type']=='bind' and info['Mounts'][0]['Destination']=='/data')
            check('Go runs under UID33',inside('for p in /proc/[0-9]*; do if [ "$(cat "$p/comm" 2>/dev/null)" = gallery ]; then sed -n "/^Uid:/p" "$p/status"; fi; done').split()[1:]==['33']*4)
            check('original data ownership and modes retained',inside("stat -c '%u:%g:%a' /data /data/seed.txt")=='33:33:755\n33:33:644')
            files=suite.json_ok('administrator environment login',suite.api('files',dir=''))
            check('original file available','seed.txt' in files['files'])
            status,_,_=suite.request('/api/file?file=seed.txt',auth=False);check('anonymous file access denied',status in (401,403))
            status,_,_=suite.api('settings',username='another-user',is_new=True,new_name='another-user',data={'password':'temporary-test-password'})
            check('web user creation disabled',status==403)
            status,_,_=suite.api('settings',load=True);check('settings administration disabled',status==403)
            status,_,body=suite.request('/')
            document=body.decode();match=re.search(r'globalThis\.__GALLERY__\s*=\s*',document)
            public=json.JSONDecoder().raw_decode(document[match.end():])[0] if match else {}
            check('configured 20 GiB upload and media limits exposed to client',status==200 and public.get('upload_max_filesize')==limit and public.get('media_max_filesize')==limit)
            check('configured image resize memory limit is 4096 MiB',public.get('image_resize_memory_limit')==4096)
            def reserve(size):
                return suite.api('upload_init', filename='reservation.bin', size=size,
                                 fingerprint='0'*64, fingerprint_algorithm='sha256-chunks-v1')
            full=suite.json_ok('20 GiB resumable file fits the documented file, request and reservation limits',reserve(limit))
            check('20 GiB plus one byte exceeds the resumable file limit',reserve(limit+1)[0]==413)
            check('a full reservation blocks another one-byte upload',reserve(1)[0]==503)
            suite.json_ok('cancel the reservation without transferring the file',suite.api('upload_cancel',id=full['id']))
            small=suite.json_ok('cancelling frees room for the next upload',reserve(1))
            suite.json_ok('release the one-byte test reservation',suite.api('upload_cancel',id=small['id']))
            suite.json_ok('small upload writes to data bind',suite.upload('','uploaded.txt',b'single mount fixture'))
            check('upload persisted in host fixture',(data/'uploaded.txt').read_bytes()==b'single mount fixture')
            original_image=helpers['png'](800,400)
            suite.json_ok('upload image for persistent cache',suite.upload('','cached-image.png',original_image))
            thumbnail=suite.api('file',method='GET',file='cached-image.png',resize='320')
            check('generate a real JPEG thumbnail',thumbnail[0]==200 and thumbnail[2].startswith(b'\xff\xd8'))
            metadata=suite.json_ok('generate real image metadata',suite.api('file_metadata',file='cached-image.png'))
            check('metadata describes the original image',metadata.get('image',{}).get('width')==800 and metadata.get('image',{}).get('height')==400)
            stats=suite.json_ok('read default persistent cache statistics',suite.request('/api/cache_stats'))
            check('default cache capacity is unlimited and enabled',stats.get('max_bytes')==0 and stats.get('enabled') is True and stats.get('scan_complete') is True and stats.get('bytes',0)>0 and stats.get('files',0)>=2)
            check('cache lives privately inside the existing data bind',inside("stat -c '%u:%g:%a' /data/.cache/gallery /data/.cache/gallery/images /data/.cache/gallery/metadata")=='33:33:700\n33:33:700\n33:33:700')
            check('ephemeral state contains no media cache',inside('test ! -e /tmp/gallery-state/cache && printf absent')=='absent')
            cached_before=cache_snapshot()
            check('both thumbnail and metadata have persistent cache files','/images/' in cached_before and '/metadata/' in cached_before)
            listed=suite.json_ok('list files after cache creation',suite.api('files',dir=''))
            check('hidden cache is absent from normal file listing','.cache' not in listed['files'])
            status,_,_=suite.api('files',dir='.cache/gallery')
            check('cache directory cannot be browsed',status in (400,403,404))
            cached_file=cached_before.splitlines()[0].split('|',1)[0].removeprefix('/data/')
            for action in ('file','download'):
                status,_,_=suite.api(action,method='GET',file=cached_file)
                check('cache payload cannot be read through '+action,status in (400,403,404))
            status,_,_=suite.request('/'+cached_file)
            check('cache payload has no public direct route',status in (400,403,404))
            form_limit=16*1024*1024
            form=b'padding='+b'x'*(form_limit-len(b'padding='))
            form_headers={'Content-Type':'application/x-www-form-urlencoded'}
            suite.json_ok('ordinary form at 16 MiB accepted',suite.request('/api/ping',form,headers=form_headers))
            status,_,_=suite.request('/api/ping',form+b'x',headers=form_headers)
            check('ordinary form above 16 MiB rejected with 413',status==413)
            del form
            upload_chunk=b'gallery-upload-boundary\n'
            upload_content=upload_chunk*(17*1024*1024//len(upload_chunk)+1)
            upload_content=upload_content[:17*1024*1024]
            suite.json_ok('17 MiB multipart upload bypasses ordinary form cap',suite.upload('','above-form-limit.txt',upload_content))
            with (data/'above-form-limit.txt').open('rb') as uploaded:
                check('17 MiB upload size and SHA-256 match',
                      (data/'above-form-limit.txt').stat().st_size==len(upload_content)
                      and hashlib.file_digest(uploaded,'sha256').digest()==hashlib.sha256(upload_content).digest())
            suite.json_ok('mixed-case multipart keeps the upload budget',suite.upload('','mixed-case-upload.txt',upload_content,media_type='Multipart/Form-Data'))
            with (data/'mixed-case-upload.txt').open('rb') as uploaded:
                check('mixed-case 17 MiB upload size and SHA-256 match',
                      (data/'mixed-case-upload.txt').stat().st_size==len(upload_content)
                      and hashlib.file_digest(uploaded,'sha256').digest()==hashlib.sha256(upload_content).digest())
            check('temporary state is private and writable',inside("stat -c '%u:%g:%a' /tmp/gallery-state; printf probe > /tmp/gallery-state/probe; cat /tmp/gallery-state/probe")=='33:33:700\nprobe')
            check('state does not appear in user data',not (data/'gallery-state').exists() and not (data/'runtime.json').exists())
            # Remove the container, not merely restart it: /tmp/gallery-state
            # must be newly created while the sole bind mount retains caches.
            first_container=info['Id']
            docker('stop','--timeout','25',name)
            docker('rm',name);running=False
            start()
            recreated=json.loads(docker('inspect',name))[0]
            check('a fresh container reuses only the same data bind',recreated['Id']!=first_container and len(recreated['Mounts'])==1 and recreated['Mounts'][0]['Type']=='bind' and recreated['Mounts'][0]['Destination']=='/data' and recreated['Mounts'][0]['Source']==info['Mounts'][0]['Source'])
            check('container recreation discards ephemeral state',inside('test ! -e /tmp/gallery-state/probe && printf fresh')=='fresh')
            check('cache identities, sizes, mtimes and hashes survive container recreation',cache_snapshot()==cached_before)
            persisted=suite.json_ok('load persisted cache accounting',suite.request('/api/cache_stats'))
            check('persisted cache remains enabled without a byte limit',persisted.get('max_bytes')==0 and persisted.get('enabled') is True and persisted.get('bytes')==stats['bytes'] and persisted.get('files')==stats['files'])
            next_thumbnail=suite.api('file',method='GET',file='cached-image.png',resize='320')
            next_metadata=suite.json_ok('read persisted image metadata',suite.api('file_metadata',file='cached-image.png'))
            check('recreated service returns identical thumbnail and metadata',next_thumbnail[0]==200 and next_thumbnail[2]==thumbnail[2] and next_metadata==metadata)
            check('cache hits after recreation preserve file identities and mtimes',cache_snapshot()==cached_before)
            check('original image bytes survive recreation',(data/'cached-image.png').read_bytes()==original_image)
            check('original data ownership remains unchanged after recreation',inside("stat -c '%u:%g:%a' /data /data/seed.txt")=='33:33:755\n33:33:644')
            result={'status':'passed','check_count':len(checks)+len(suite.checks),'checks':checks+suite.checks,'timestamp_utc':time.strftime('%Y-%m-%dT%H:%M:%SZ',time.gmtime()),'source_sha256':helpers['source_fingerprint'](),'image_id':info['Image'],'mount_type':'bind','cache_dir':'/data/.cache/gallery','cache_max_bytes':persisted['max_bytes'],'container_recreated':True,'upload_fixture_bytes':len(upload_content),'full_gib_upload_performed':False}
            if args.report:
                args.report.parent.mkdir(parents=True,exist_ok=True);args.report.write_text(json.dumps(result,indent=2)+'\n')
            print('PASS single-mount Docker deployment: '+str(result['check_count'])+' checks',flush=True)
        except Exception:
            if running:subprocess.run(['docker','logs','--tail','15',name],check=False)
            raise
        finally:
            if running:subprocess.run(['docker','rm','--force',name],check=False,stdout=subprocess.DEVNULL)
            # Restore permissions only in the generated fixture for host-side cleanup.
            subprocess.run(['docker',*fixture,'chmod -R a+rwX /data'],check=False,stdout=subprocess.DEVNULL)


if __name__=='__main__':main()
