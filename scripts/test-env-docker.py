#!/usr/bin/env python3
"""Exercise the root bootstrap and environment-only deployment using disposable Docker volumes."""
import argparse
import json
import runpy
import secrets
import socket
import subprocess
import time
import uuid
from pathlib import Path


def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--image',default='gallery:local')
    parser.add_argument('--report',type=Path)
    args=parser.parse_args()
    root=Path(__file__).resolve().parent.parent
    helpers=runpy.run_path(str(root/'scripts/test-deployment.py'))
    name='gallery-env-'+uuid.uuid4().hex[:10]
    data=name+'-data'
    state=name+'-state'
    password=secrets.token_urlsafe(24)
    with socket.socket() as sock:
        sock.bind(('127.0.0.1',0));port=sock.getsockname()[1]
    checks=[]
    def check(label,condition):
        if not condition:raise AssertionError(label)
        checks.append(label);print('PASS '+label,flush=True)
    def docker(*parts,**kwargs):
        return subprocess.check_output(['docker',*parts],text=True,**kwargs).strip()
    def inside(command):return docker('exec','--user','33:33',name,'sh','-c',command)
    def healthy(suite):
        deadline=time.monotonic()+40
        while time.monotonic()<deadline:
            try:
                if suite.request('/healthz',auth=False)[0]==200:return
            except OSError:pass
            time.sleep(.2)
        raise AssertionError('Service did not become healthy')
    running=False
    created=[]
    try:
        for volume in (data,state):
            docker('volume','create',volume);created.append(volume)
        # Every path here belongs to this generated test volume, never to host data.
        docker('run','--rm','--user','0:0','--mount',f'type=volume,src={data},dst=/data','--entrypoint','sh',args.image,'-c',
               'mkdir -p /data/sub; printf seed > /data/seed.txt; printf untouched > /data/untouched.txt; chown 33:33 /data /data/sub /data/seed.txt; chown 44:44 /data/untouched.txt; chmod 0755 /data /data/sub; chmod 0644 /data/seed.txt /data/untouched.txt')
        alias=subprocess.run(['docker','run','--rm','--user','0:0','--mount',f'type=volume,src={data},dst=/data',
                              '--mount',f'type=volume,src={data},dst=/state','-e','GALLERY_RUN_UID=77','-e','GALLERY_RUN_GID=77',args.image,'-check'],text=True,capture_output=True)
        check('identical data/state mount aliases rejected before ownership change',alias.returncode!=0 and 'must not mount the same directory' in alias.stderr)
        original=docker('run','--rm','--entrypoint','sh','--mount',f'type=volume,src={data},dst=/data',args.image,'-c',"stat -c '%u:%g:%a' /data /data/seed.txt")
        check('rejected alias does not modify data permissions',original=='33:33:755\n33:33:644')
        options=['--user','0:0','--init','--read-only','--cap-drop','ALL']
        for capability in ('CHOWN','SETUID','SETGID','SETPCAP'):options+=['--cap-add',capability]
        options+=['--security-opt','no-new-privileges:true','--tmpfs','/tmp:rw,noexec,nosuid,size=256m,mode=1777',
                  '--mount',f'type=volume,src={data},dst=/data','--mount',f'type=volume,src={state},dst=/state']
        environment={'GALLERY_USERNAME':'env-admin','GALLERY_PASSWORD':password,'GALLERY_RUN_UID':'33','GALLERY_RUN_GID':'33',
                     'GALLERY_ALLOW_ALL':'true','GALLERY_ALLOW_SETTINGS':'true','GALLERY_LAYOUT':'list','GALLERY_UPLOAD_MAX_FILESIZE':'128'}
        command=['run','--detach','--name',name,'--publish',f'127.0.0.1:{port}:8080',*options]
        for key,value in environment.items():command+=['-e',key+'='+value]
        docker(*command,args.image);running=True
        suite=helpers['Suite'](f'http://127.0.0.1:{port}','env-admin',password)
        healthy(suite)
        files=suite.json_ok('environment-only login and file listing',suite.api('files',dir=''))
        check('existing UID33 file is readable','seed.txt' in files['files'])
        status=inside('for p in /proc/[0-9]*; do if [ "$(cat "$p/comm" 2>/dev/null)" = gallery ]; then cat "$p/status"; fi; done')
        values={line.split(':',1)[0]:line.split(':',1)[1].strip() for line in status.splitlines() if ':' in line}
        check('Go process runs as UID/GID 33',values.get('Uid','').split()==['33']*4 and values.get('Gid','').split()==['33']*4)
        check('Go supplementary groups are empty',values.get('Groups')=='')
        check('Go has zero inherited/permitted/effective/bounding/ambient capabilities',all(int(values.get(key,'1'),16)==0 for key in ('CapInh','CapPrm','CapEff','CapBnd','CapAmb')))
        check('Go cannot acquire new privileges',values.get('NoNewPrivs')=='1')
        check('state volume initialized as private UID33 directory',inside("stat -c '%u:%g:%a' /state")=='33:33:700')
        before=inside("stat -c '%u:%g:%a' /data /data/sub /data/seed.txt /data/untouched.txt")
        check('original data ownership and modes unchanged',before=='33:33:755\n33:33:755\n33:33:644\n44:44:644')
        suite.json_ok('write using environment permissions',suite.api('new_file',items=[{'path':'','is_dir':True}],name='created.txt'))
        suite.json_ok('upload through UID33 permissions',suite.upload('sub','uploaded.txt',b'upload fixture'))
        status,_,_=suite.upload('sub','oversize.txt',b'x'*256)
        check('numeric upload limit from environment enforced',status in (400,413))
        settings=suite.json_ok('administration enabled by environment',suite.api('settings',load=True))
        check('string option from environment applied',settings['default']['layout']=='list')
        status,_,_=suite.api('settings',is_default=True,data={'layout':'grid'})
        check('web settings cannot override environment option',status in (400,403))
        suite.json_ok('private state is writable',suite.api('settings',is_default=True,data={'cache_key':17}))
        check('state file created by UID33',inside("stat -c '%u:%g:%a' /state/runtime.json")=='33:33:600')
        docker('restart',name);healthy(suite)
        settings=suite.json_ok('restart retains environment authentication',suite.api('settings',load=True))
        check('persistent state survives root bootstrap restart',settings['default']['cache_key']==17 and settings['default']['layout']=='list')
        check('restart leaves original data untouched',inside("stat -c '%u:%g:%a' /data /data/sub /data/seed.txt /data/untouched.txt")==before)
        check('no configuration or password file mounted',all(m['Destination'] in ('/data','/state','/tmp') for m in json.loads(docker('inspect',name))[0]['Mounts']))
        result={'status':'passed','check_count':len(checks)+len(suite.checks),'checks':checks+suite.checks,'timestamp_utc':time.strftime('%Y-%m-%dT%H:%M:%SZ',time.gmtime()),'image_id':json.loads(docker('image','inspect',args.image))[0]['Id'],'source_sha256':helpers['source_fingerprint']()}
        if args.report:
            args.report.parent.mkdir(parents=True,exist_ok=True);args.report.write_text(json.dumps(result,indent=2)+'\n')
        print('PASS environment-only Docker deployment: '+str(result['check_count'])+' checks',flush=True)
    except Exception:
        if running:subprocess.run(['docker','logs','--tail','20',name],check=False)
        raise
    finally:
        if running:subprocess.run(['docker','rm','--force',name],check=False,stdout=subprocess.DEVNULL)
        for volume in created:subprocess.run(['docker','volume','rm',volume],check=False,stdout=subprocess.DEVNULL)


if __name__=='__main__':main()
