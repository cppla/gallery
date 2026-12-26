#!/usr/bin/env python3
"""Exercise an isolated Gallery deployment over real HTTP. Never points at production data."""
import argparse
import base64
import binascii
import contextlib
import http.client
import http.cookiejar
import hashlib
import io
import json
import os
from pathlib import Path
import secrets
import shutil
import socket
import struct
import subprocess
import tempfile
import time
import urllib.error
import urllib.parse
import urllib.request
import uuid
import zipfile
import zlib

class Suite:
    def __init__(self, base, username, password):
        self.base = base
        self.username, self.password = username, password
        self.authorization = 'Basic ' + base64.b64encode(f'{username}:{password}'.encode()).decode()
        self.private_values = [password, self.authorization, self.authorization.split(' ', 1)[1]]
        self.checks = []

    def request(self, route='/', body=None, method=None, auth=True, headers=None, timeout=75):
        h = dict(headers or {})
        if auth: h['Authorization'] = self.authorization
        if isinstance(body, dict):
            body = json.dumps(body, ensure_ascii=False).encode()
            h['Content-Type'] = 'application/json'
        # A server may reject an oversized upload before its body finishes.
        # urllib discards that response on a send-side BrokenPipe; retain the
        # connection and require the actual HTTP error response instead.
        if isinstance(body, bytes):
            url = urllib.parse.urlsplit(self.base + route)
            connection_class = http.client.HTTPSConnection if url.scheme == 'https' else http.client.HTTPConnection
            connection = connection_class(url.hostname, url.port, timeout=timeout)
            try:
                target = urllib.parse.urlunsplit(('', '', url.path, url.query, ''))
                try:
                    connection.request(method or 'POST', target, body=body, headers=h)
                except (BrokenPipeError, ConnectionResetError):
                    pass
                with connection.getresponse() as response:
                    return response.status, dict(response.headers), response.read()
            finally:
                connection.close()
        req = urllib.request.Request(self.base + route, data=body, method=method, headers=h)
        try:
            response = urllib.request.urlopen(req, timeout=timeout)
        except urllib.error.HTTPError as error:
            response = error
        with response:
            return response.status, dict(response.headers), response.read()

    def api(self, action, payload=None, method='POST', **params):
        if method == 'POST':
            return self.request('/api/' + action, body=payload if payload is not None else params, method='POST')
        return self.request('/api/' + action + '?' + urllib.parse.urlencode(params), method=method)

    def expect(self, name, condition, detail=''):
        if not condition: raise AssertionError(name + (': ' + detail if detail else ''))
        self.checks.append(name)
        print('PASS ' + name, flush=True)

    def json_ok(self, name, result):
        status, _, body = result
        try: payload = json.loads(body)
        except ValueError: payload = None
        self.expect(name, status == 200 and payload is not None and (not isinstance(payload,dict) or not payload.get('error')) and (not isinstance(payload,dict) or payload.get('success',True) is not False), f'HTTP {status}, response {body[:250]!r}')
        return payload

    def upload(self, directory, name, content, relative=None, fields=None, media_type='multipart/form-data'):
        boundary = 'gallery-' + uuid.uuid4().hex
        chunks = []
        if relative is not None:
            chunks.append(f'--{boundary}\r\nContent-Disposition: form-data; name="relativePath"\r\n\r\n{relative}\r\n'.encode())
        for field_name,value in fields or []:
            chunks.append(f'--{boundary}\r\nContent-Disposition: form-data; name="{field_name}"\r\n\r\n{value}\r\n'.encode())
        chunks.extend([f'--{boundary}\r\nContent-Disposition: form-data; name="file"; filename="{name}"\r\nContent-Type: application/octet-stream\r\n\r\n'.encode(),content,f'\r\n--{boundary}--\r\n'.encode()])
        route='/api/upload?' + urllib.parse.urlencode({'dir':directory})
        return self.request(route, b''.join(chunks), 'POST', headers={'Content-Type':media_type+'; boundary='+boundary})

def png(width=800, height=400):
    def chunk(kind,data): return struct.pack('!I',len(data))+kind+data+struct.pack('!I',binascii.crc32(kind+data)&0xffffffff)
    rows = b''.join(b'\0'+bytes((35,110,180))*width for _ in range(height))
    return b'\x89PNG\r\n\x1a\n'+chunk(b'IHDR',struct.pack('!2I5B',width,height,8,2,0,0,0))+chunk(b'IDAT',zlib.compress(rows))+chunk(b'IEND',b'')

def pdf():
    objects=[b'<< /Type /Catalog /Pages 2 0 R >>',b'<< /Type /Pages /Kids [3 0 R] /Count 1 >>',b'<< /Type /Page /Parent 2 0 R /MediaBox [0 0 320 200] /Resources << /Font << /F1 4 0 R >> >> /Contents 5 0 R >>',b'<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>']
    stream=b'BT /F1 24 Tf 20 100 Td (Gallery PDF smoke) Tj ET'
    objects.append(b'<< /Length '+str(len(stream)).encode()+b' >>\nstream\n'+stream+b'\nendstream')
    output=bytearray(b'%PDF-1.4\n'); offsets=[0]
    for number,body in enumerate(objects,1): offsets.append(len(output));output.extend(f'{number} 0 obj\n'.encode()+body+b'\nendobj\n')
    start=len(output);output.extend(f'xref\n0 {len(offsets)}\n0000000000 65535 f \n'.encode())
    for offset in offsets[1:]:output.extend(f'{offset:010d} 00000 n \n'.encode())
    output.extend(f'trailer\n<< /Size {len(offsets)} /Root 1 0 R >>\nstartxref\n{start}\n%%EOF\n'.encode())
    return bytes(output)

def item(name, directory=False):return {'path':name,'is_dir':directory}

def header_value(headers, name):
    return next((value for key,value in headers.items() if key.lower()==name.lower()), '')

def safe_service_logs(text, private_values):
    for value in sorted(set(private_values), key=len, reverse=True):
        if value:
            text=text.replace(value, '[REDACTED TEST VALUE]')
    return text

def run_request_safety_checks(s, read_service_logs):
    """Verify production timeouts and audit events on this isolated service."""
    forged_id='untrusted-client-id-'+uuid.uuid4().hex
    status,headers,body=s.request('/api/session',auth=False,headers={'X-Request-ID':forged_id})
    initial_id=header_value(headers,'X-Request-ID')
    session=json.loads(body)
    csrf=session.get('csrf_token','')
    if csrf:s.private_values.append(csrf)
    status2,headers2,_=s.request('/healthz',auth=False)
    second_id=header_value(headers2,'X-Request-ID')
    s.expect('server generates distinct request IDs instead of echoing client input',
             status==200 and status2==200 and bool(initial_id) and bool(second_id)
             and initial_id!=second_id and forged_id not in (initial_id,second_id))

    filename='audit-collision-'+uuid.uuid4().hex+'.txt'
    uploads=[]
    for number in (1,2):
        marker='private-audit-body-'+secrets.token_urlsafe(24)
        s.private_values.append(marker)
        status,headers,body=s.upload('',filename,marker.encode())
        payload=json.loads(body)
        destination=payload.get('path','')
        s.expect(f'audit upload {number} returns its committed destination',
                 status==200 and payload.get('success') is True and bool(destination))
        read_status,_,saved=s.api('file',method='GET',file=destination)
        s.expect(f'audit upload {number} saved content matches',read_status==200 and saved==marker.encode())
        uploads.append((header_value(headers,'X-Request-ID'),destination))
    s.expect('audit collision preserves two distinct files',uploads[0][1]!=uploads[1][1])

    url=urllib.parse.urlsplit(s.base)
    if url.scheme!='http' or url.hostname not in ('127.0.0.1','localhost'):
        raise RuntimeError('Request safety tests require their own loopback HTTP service')
    failed_user='audit-denied-'+uuid.uuid4().hex[:12]
    failed_password=secrets.token_urlsafe(24)
    failed_authorization='Basic '+base64.b64encode(f'{failed_user}:{failed_password}'.encode()).decode()
    s.private_values.extend((failed_password,failed_authorization,failed_authorization.split(' ',1)[1]))
    connection=http.client.HTTPConnection(url.hostname,url.port,timeout=3)
    try:
        started=time.monotonic()
        connection.putrequest('POST','/api/files')
        connection.putheader('Content-Type','application/json')
        connection.putheader('Content-Length','64')
        connection.putheader('Authorization',failed_authorization)
        try:connection.endheaders(b'{')
        except (BrokenPipeError,ConnectionResetError):pass
        with connection.getresponse() as response:
            failed_status=response.status
            failed_id=response.getheader('X-Request-ID','')
            failed_closes=response.will_close
            response.read()
        early_seconds=time.monotonic()-started
    finally:
        connection.close()
    s.expect('failed Basic request rejects incomplete body without draining',
             failed_status==401 and failed_closes and early_seconds<3,
             f'HTTP {failed_status}, elapsed {early_seconds:.3f}s')

    # Exactly one incomplete login request waits for the real production
    # 30-second idle limit. A second, ordinary health request verifies service
    # availability while it waits. No concurrency flood or exhaustion test.
    connection=http.client.HTTPConnection(url.hostname,url.port,timeout=39)
    try:
        started=time.monotonic()
        connection.putrequest('POST','/api/login')
        connection.putheader('Content-Type','application/json')
        connection.putheader('Content-Length','64')
        connection.endheaders(b'{"username":')
        health_status,_,_=s.request('/healthz',auth=False,timeout=3)
        s.expect('healthy request succeeds while one login body is idle',health_status==200)
        with connection.getresponse() as response:
            idle_status=response.status
            idle_id=response.getheader('X-Request-ID','')
            idle_closes=response.will_close
            response.read()
        idle_seconds=time.monotonic()-started
    finally:
        connection.close()
    s.expect('production login body idle limit returns 408 after 30 seconds',
             idle_status==408 and 28<=idle_seconds<=38,
             f'HTTP {idle_status}, elapsed {idle_seconds:.3f}s')
    s.expect('timed-out login closes the incomplete request connection',idle_closes)
    status,_,_=s.request('/healthz',auth=False,timeout=3)
    s.expect('service remains healthy after body timeout',status==200)

    wanted={initial_id,second_id,failed_id,idle_id,*[request_id for request_id,_ in uploads]}
    s.expect('audited responses have independent nonempty request IDs',
             '' not in wanted and len(wanted)==6)
    deadline=time.monotonic()+4
    events={}
    while True:
        logs=read_service_logs()
        for line in logs.splitlines():
            try:event=json.loads(line)
            except ValueError:continue
            if isinstance(event,dict) and event.get('msg')=='request':
                events[event.get('request_id','')]=event
        if wanted.issubset(events) or time.monotonic()>=deadline:break
        time.sleep(0.05)
    s.expect('request IDs correlate HTTP responses with completed audit events',wanted.issubset(events))
    for number,(request_id,destination) in enumerate(uploads,1):
        event=events[request_id]
        operations=event.get('operations',[])
        s.expect(f'audit upload {number} records actual destination and success',
                 event.get('path')=='/api/upload' and event.get('status')==200
                 and event.get('username')==s.username and event.get('outcome')=='succeeded'
                 and any(operation.get('source')==filename and operation.get('destination')==destination
                         and operation.get('outcome')=='succeeded' for operation in operations))
    failure=events[failed_id]
    s.expect('failed Basic audit records attempted account without authenticating it',
             failure.get('status')==401 and failure.get('outcome')=='failed'
             and failure.get('attempted_username')==failed_user and failure.get('username')=='')
    s.expect('body timeout is audited as a failed 408',
             events[idle_id].get('status')==408 and events[idle_id].get('outcome')=='failed')
    s.expect('audit logs omit credentials tokens and uploaded contents',
             all(value not in logs for value in s.private_values if value))
    return {'ordinary_login_idle_seconds':round(idle_seconds,3),
            'early_rejection_seconds':round(early_seconds,3),
            'audited_upload_destinations':[destination for _,destination in uploads],
            'incomplete_login_connections':1}

def run_username_startup_check(s,args,folder):
    """Reject an invalid ENV administrator with an isolated -check process."""
    check_root=folder/'invalid-username-data';check_state=folder/'invalid-username-state'
    check_root.mkdir();check_state.mkdir()
    env={key:value for key,value in os.environ.items() if not key.startswith('GALLERY_')}
    env.update({'GALLERY_USERNAME':'u'*101,'GALLERY_PASSWORD':s.password})
    check_name='gallery-invalid-user-'+uuid.uuid4().hex[:10]
    try:
        if args.mode=='docker':
            command=['docker','run','--rm','--name',check_name,'--network','none','--read-only',
                     '--cap-drop=ALL','--security-opt=no-new-privileges',
                     '--tmpfs','/data:rw,nosuid,nodev,mode=1777','--tmpfs','/state:rw,nosuid,nodev,mode=1777',
                     '--env','GALLERY_USERNAME','--env','GALLERY_PASSWORD',args.image,'-check']
        else:
            env.update({'GALLERY_ROOT':str(check_root),'GALLERY_STATE_DIR':str(check_state)})
            command=[str(Path(args.binary).resolve()),'-check']
        checked=subprocess.run(command,env=env,stdout=subprocess.PIPE,stderr=subprocess.STDOUT,text=True,timeout=15)
    finally:
        if args.mode=='docker':
            subprocess.run(['docker','rm','--force',check_name],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL,check=False)
    diagnostic=checked.stdout
    s.expect('overlong environment administrator username is rejected at startup',
             checked.returncode!=0 and 'administrator username' in diagnostic and '100' in diagnostic)
    s.expect('invalid startup diagnostic does not expose administrator password',s.password not in diagnostic)
    return {'username_bytes':101,'exit_code':checked.returncode}

def run_checks(s, data, media_required):
    status,_,body=s.request('/healthz',auth=False);s.expect('health endpoint',status==200 and json.loads(body)['status']=='ok')
    status,_,body=s.request('/api/file?file=seed.txt',auth=False);s.expect('unauthenticated file blocked',status in (401,403))
    d=s.json_ok('directory JSON',s.api('files',dir=''));s.expect('seed listed', 'seed.txt' in d.get('files',{}))
    status,headers,body=s.api('files_stream',dir='')
    events=[json.loads(line) for line in body.splitlines() if line]
    s.expect('streamed directory framing',status==200 and headers.get('Content-Type','').startswith('application/x-ndjson') and headers.get('X-Accel-Buffering')=='no' and events[0]['type']=='directory' and events[-1]['type']=='done')
    streamed=[entry for event in events if event['type']=='files' for entry in event['files']]
    s.expect('lightweight stream preserves directory visibility',set(entry['basename'] for entry in streamed)==set(d['files']) and all('image' not in entry for entry in streamed))
    metadata=s.json_ok('on-demand image metadata',s.api('file_metadata',file='sample.png'))
    s.expect('on-demand metadata dimensions',metadata.get('path')=='sample.png' and metadata.get('image',{}).get('width')==800 and metadata.get('image',{}).get('height')==400)
    status,_,_=s.request('/api/files_stream',{'dir':''},auth=False);s.expect('unauthenticated stream denied',status==401)
    s.json_ok('directory tree',s.api('dirs'))
    s.json_ok('session ping',s.api('ping'))
    status,headers,body=s.api('file',method='GET',file='seed.txt');s.expect('file content',status==200 and body==b'0123456789\n')
    status,headers,body=s.request('/api/file?file=seed.txt',headers={'Range':'bytes=2-5'});s.expect('HTTP byte range',status==206 and body==b'2345' and 'Content-Range' in headers)
    status,headers,body=s.api('download',method='GET',file='seed.txt');s.expect('forced download',status==200 and 'attachment' in headers.get('Content-Disposition',''))
    status,_,body=s.api('load_text_file',file='seed.txt');s.expect('text editor read',status==200 and body==b'0123456789\n')
    for name in ['工作区','目标','解压']:
        s.json_ok('new folder '+name,s.api('new_folder',items=[item('',True)],name=name))
    s.json_ok('new file',s.api('new_file',items=[item('工作区',True)],name='notes.txt'))
    content='中文文件\nsecond line\n'
    s.json_ok('text edit',s.api('text_edit',items=[item('工作区/notes.txt')],text=content))
    status,_,body=s.api('file',method='GET',file='工作区/notes.txt');s.expect('Unicode path and saved text',status==200 and body.decode()==content)
    s.json_ok('multipart upload',s.upload('工作区','upload.txt',b'upload-content'))
    s.json_ok('folder upload',s.upload('工作区','nested.txt',b'nested-content','sub/nested.txt'))
    status,_,body=s.api('file',method='GET',file='工作区/sub/nested.txt');s.expect('folder upload structure',status==200 and body==b'nested-content')
    s.json_ok('upload collision increments',s.upload('工作区','upload.txt',b'second-upload'))
    files=s.json_ok('collision listing',s.api('files',dir='工作区'))['files'];s.expect('collision preserved original',len([n for n in files if n.startswith('upload')])==2)
    s.json_ok('rename',s.api('rename',items=[item('工作区/upload.txt')],name='renamed.txt'))
    s.json_ok('duplicate',s.api('duplicate',items=[item('工作区/renamed.txt')],name='copy.txt'))
    s.json_ok('copy',s.api('copy',items=[item('工作区/renamed.txt')],dir='目标'))
    s.json_ok('move',s.api('move',items=[item('目标/renamed.txt')],dir='解压'))
    status,_,_=s.api('file',method='GET',file='目标/renamed.txt');s.expect('move removed source',status==404)
    downloads=s.json_ok('recursive download list',s.api('get_downloadables',items=[item('工作区',True)]));s.expect('download list nonempty',bool(downloads))
    s.json_ok('ZIP create',s.api('zip',items=[item('工作区/notes.txt'),item('工作区/renamed.txt')],name='bundle.zip'))
    status,_,body=s.api('download',method='GET',file='工作区/bundle.zip');s.expect('ZIP readable',status==200 and zipfile.is_zipfile(io.BytesIO(body)))
    with zipfile.ZipFile(io.BytesIO(body)) as z:
        expected={n:z.read(n) for n in z.namelist() if not n.endswith('/')}
        s.expect('ZIP data intact',content.encode() in expected.values() and b'upload-content' in expected.values())
    s.json_ok('ZIP extraction',s.api('unzip',items=[item('工作区/bundle.zip')],dir='目标'))
    for name,value in expected.items():
        status,_,actual=s.api('file',method='GET',file='目标/'+name);s.expect('extracted '+name,status==200 and actual==value)
    status,_,body=s.api('download_dir_zip',method='GET',dir='工作区');s.expect('directory ZIP download',status==200 and zipfile.is_zipfile(io.BytesIO(body)))
    status,_,body=s.api('download_selection_zip',method='GET',items=json.dumps([item('工作区/notes.txt'),item('解压/renamed.txt')]));s.expect('selected files ZIP download',status==200 and zipfile.is_zipfile(io.BytesIO(body)))
    with zipfile.ZipFile(io.BytesIO(body)) as z:
        values=[z.read(n) for n in z.namelist() if not n.endswith('/')];s.expect('selected ZIP contents',len(values)==2 and content.encode() in values and b'upload-content' in values)
    for target in ['../outside-secret.txt','/etc/passwd','.private/config.json','escape-link']:
        status,_,body=s.api('file',method='GET',file=target);s.expect('blocked unsafe read '+target,status in (400,403,404) and b'OUTSIDE-SENTINEL' not in body)
    status,_,_=s.api('new_file',items=[item('',True)],name='../bad.txt');s.expect('traversal write rejected',status in (400,403))
    status,_,_=s.upload('工作区','escape.txt',b'bad','../escape.txt');s.expect('upload traversal rejected',status in (400,403))
    malicious=io.BytesIO()
    with zipfile.ZipFile(malicious,'w',zipfile.ZIP_DEFLATED) as z:z.writestr('../../outside-secret.txt',b'overwritten')
    s.json_ok('upload test archive',s.upload('工作区','malicious.zip',malicious.getvalue()))
    status,_,_=s.api('unzip',items=[item('工作区/malicious.zip')],dir='目标');s.expect('ZIP slip rejected',status in (400,403,422))
    s.expect('outside sentinel unchanged',data.parent.joinpath('outside-secret.txt').read_bytes()==b'OUTSIDE-SENTINEL')
    status,_,_=s.upload('工作区','oversize.bin',b'x'*(2*1024*1024));s.expect('upload size limit',status in (400,413))
    for label,fields,accepted in (
        ('field-count-boundary',[(f'field-{i}','') for i in range(32)],True),
        ('field-count-exceeded',[(f'field-{i}','') for i in range(33)],False),
        ('field-name-exceeded',[('n'*257,'')],False),
    ):
        name=label+'.txt';status,_,_=s.upload('工作区',name,b'bounded metadata fixture',fields=fields)
        saved=data/'工作区'/name
        s.expect('upload metadata '+label,
                 status==200 and saved.read_bytes()==b'bounded metadata fixture' if accepted
                 else status in (400,413) and not saved.exists())
    status,_,_=s.request('/api/new_file',{'items':[item('',True)],'name':'csrf.txt'},'POST',headers={'Origin':'https://untrusted.invalid'});s.expect('cross-origin write rejected',status==403)
    s.json_ok('script stored as inert data',s.upload('工作区','inert.php',b'<?php echo "NEVER_EXECUTE"; ?>'))
    status,headers,body=s.api('file',method='GET',file='工作区/inert.php');s.expect('uploaded PHP never executes',status in (200,403) and (status==403 or (b'<?php' in body and 'attachment' in headers.get('Content-Disposition',''))))
    xml_document=b'<?xml version="1.0"?><html xmlns="http://www.w3.org/1999/xhtml"><body>Generated isolation fixture</body></html>'
    for name in ('document.unknown','document'):
        s.json_ok('upload XML fixture '+name,s.upload('工作区',name,xml_document))
        target='工作区/'+name
        routes=('/api/file?'+urllib.parse.urlencode({'file':target}),'/'+urllib.parse.quote(target))
        for index,route in enumerate(routes):
            status,headers,body=s.request(route,method='GET')
            s.expect(f'XML isolated via {"API" if index==0 else "direct path"}: {name}',status==200 and body==xml_document and headers.get('Content-Disposition','').startswith('attachment;') and headers.get('Content-Security-Policy')=="sandbox; default-src 'none'" and headers.get('X-Content-Type-Options')=='nosniff')
    status,headers,body=s.api('file',method='GET',file='sample.png',resize='320');s.expect('image thumbnail',status==200 and headers.get('Content-Type','').startswith('image/') and len(body)>50)
    status,headers,body=s.api('preview',method='GET',dir='');s.expect('folder preview',status==200 and headers.get('Content-Type','').startswith('image/'))
    status,headers,body=s.api('file',method='GET',file='sample.pdf',pdf_thumb='1',resize='320');s.expect('PDF thumbnail',status==200 and headers.get('Content-Type','').startswith('image/') if media_required else status in (200,400,503),f'HTTP {status}')
    if (data/'sample.mp4').exists():
        status,headers,body=s.api('file',method='GET',file='sample.mp4',video_thumb='1',resize='320');s.expect('video thumbnail',status==200 and headers.get('Content-Type','').startswith('image/'),f'HTTP {status}')
        if media_required:
            status,headers,body=s.api('file',method='GET',file='sample.mp4',video_preview='1')
            s.expect('video hover preview',status==200 and headers.get('Content-Type')=='video/mp4' and body[4:8]==b'ftyp',f'HTTP {status}')
    test_session_and_users(s)
    settings=s.json_ok('settings load',s.api('settings',load=True));s.expect('settings use JSON objects',isinstance(settings.get('default'),dict))
    s.json_ok('settings persist',s.api('settings',is_default=True,data={'layout':'rows'}))
    settings=s.json_ok('settings reload',s.api('settings',load=True));s.expect('settings value persisted',settings['default'].get('layout')=='rows')
    status,_,body=s.request('/api/version');s.expect('service version',status==200 and json.loads(body).get('service')=='gallery')
    s.json_ok('cache cleanup dry run',s.api('clean_cache',test=True))
    s.json_ok('administrative task dry run',s.api('tasks',test=True))
    status,_,body=s.api('tests',method='GET');s.expect('diagnostics',status==200)
    s.json_ok('delete test files',s.api('delete',items=[item('工作区',True),item('目标',True),item('解压',True)]))
    status,_,_=s.api('file',method='GET',file='工作区/notes.txt');s.expect('deleted file unavailable',status==404)
    status,_,_=s.api('delete',items=[item('',True)]);s.expect('cannot delete root',status in (400,403))
    s.expect('outside sentinel final',data.parent.joinpath('outside-secret.txt').read_bytes()==b'OUTSIDE-SENTINEL')
    status,_,body=s.request('/');s.expect('independent frontend document',status==200 and b'gallery-app' in body)
    for name,kind in [('app.js','javascript'),('app.css','css')]:
        status,headers,body=s.request('/'+name);s.expect('embedded '+name,status==200 and kind in headers.get('Content-Type','') and len(body)>100)
    status,_,_=s.api('new_file',method='GET',name='unsafe-get.txt');s.expect('GET mutation rejected',status==405)
    return s.checks

def test_session_and_users(s):
    jar=http.cookiejar.CookieJar()
    browser=urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar))
    def request(path, data=None, token=None):
        headers={}
        if data is not None:headers['Content-Type']='application/json';data=json.dumps(data).encode()
        if token:headers['X-Gallery-CSRF']=token
        req=urllib.request.Request(s.base+path,data=data,headers=headers)
        try:res=browser.open(req,timeout=20)
        except urllib.error.HTTPError as err:res=err
        with res:return res.status,dict(res.headers),res.read()
    status,_,body=request('/api/session');session=json.loads(body)
    s.expect('anonymous session token',status==200 and bool(session.get('csrf_token')) and not session['authenticated'])
    s.private_values.append(session['csrf_token'])
    status,_,body=request('/api/login',{'username':s.username,'password':s.password},session['csrf_token'])
    payload=json.loads(body);s.expect('cookie login',status==200 and payload.get('success') is True)
    token=payload['session_token'];s.expect('CSRF rotates on login',token!=session['csrf_token'])
    s.private_values.extend([token]+[cookie.value for cookie in jar])
    status,_,_=request('/api/new_file',{'items':[item('工作区',True)],'name':'csrf-denied.txt'})
    s.expect('cookie write requires CSRF',status==403)
    status,_,body=request('/api/new_file',{'items':[item('工作区',True)],'name':'csrf-ok.txt'},token)
    s.expect('cookie write with CSRF',status==200 and json.loads(body).get('success') is True)
    status,_,_=request('/logout');s.expect('GET logout rejected',status==405)
    status,_,_=request('/logout',{});s.expect('cookie logout requires CSRF',status==403)
    status,_,body=request('/api/session');s.expect('rejected logout preserves session',status==200 and json.loads(body)['authenticated'])
    status,_,body=request('/logout',{},token);s.expect('CSRF-protected logout succeeds',status==200 and json.loads(body).get('success') is True)
    status,_,_=request('/api/file?file=seed.txt');s.expect('logout revokes session',status==401)
    viewer_pass=secrets.token_urlsafe(20)
    s.private_values.extend((viewer_pass,base64.b64encode(f'viewer:{viewer_pass}'.encode()).decode()))
    viewer_config={'password':viewer_pass,'root':'工作区','allow_all':False,'allow_settings':False,'allow_tests':False}
    s.json_ok('create scoped user',s.api('settings',username='viewer',new_name='viewer',is_new=True,data=viewer_config))
    viewer=Suite(s.base,'viewer',viewer_pass)
    status,_,body=viewer.api('files',dir='');data=json.loads(body)
    s.expect('user scoped directory',status==200 and 'notes.txt' in data.get('files',{}) and 'seed.txt' not in data.get('files',{}))
    status,_,body=viewer.api('files_stream',dir='')
    scoped_events=[json.loads(line) for line in body.splitlines() if line]
    scoped_names={entry['basename'] for event in scoped_events if event['type']=='files' for entry in event['files']}
    s.expect('stream respects scoped user root',status==200 and scoped_events[-1]['type']=='done' and 'notes.txt' in scoped_names and 'seed.txt' not in scoped_names)
    status,_,_=viewer.api('file_metadata',file='../sample.png');s.expect('metadata root escape blocked',status in (400,403,404))
    status,_,_=viewer.api('new_file',items=[item('',True)],name='forbidden.txt');s.expect('user write permission enforced',status==403)
    status,_,_=viewer.api('settings',load=True);s.expect('user administration denied',status==403)
    status,_,_=viewer.api('file',method='GET',file='../seed.txt');s.expect('user root escape blocked',status in (400,403,404))
    s.json_ok('remove scoped user',s.api('settings',username='viewer',remove=True))
    status,_,_=viewer.api('files',dir='');s.expect('removed credentials revoked',status==401)

def source_fingerprint():
    root=Path(__file__).resolve().parent.parent
    names=['go.mod','go.sum','Dockerfile','compose.yaml','Makefile','.github/workflows/ci.yml','scripts/test-deployment.py','scripts/test-security-regressions.py','scripts/test-compose.py','scripts/docker-entrypoint.sh','scripts/test-env-docker.py','scripts/test-single-mount-docker.py','scripts/test-ui.cjs','scripts/test-upload-queue.cjs','scripts/test-browse-performance.cjs','scripts/generate-brand.cjs']
    for directory in ('cmd','internal'):
        names.extend(str(p.relative_to(root)) for p in (root/directory).rglob('*') if p.is_file() and not any(part.startswith('._') or part=='.DS_Store' for part in p.relative_to(root).parts))
    names.extend(['scripts/testdata/hold-downloads/main.go','scripts/test-lifecycle.py','scripts/test-lifecycle.cjs','scripts/test-trash-empty.cjs','scripts/test-upload-hash.cjs','scripts/test-resume-ack.cjs','scripts/test-resume-ack-runtime.cjs','scripts/test-resume-ack-runtime.py','scripts/test-editor-save.cjs','scripts/test-shutdown.py','scripts/test-consistency.py','scripts/build-image.sh','.github/workflows/release.yml'])
    names.extend(['scripts/test-thumbnail-csp.py','scripts/test-thumbnail-csp.cjs','scripts/test-fixture-cleanup.py','scripts/test-viewer-history.cjs','scripts/test-album-session.cjs','scripts/test-viewer-photos.cjs','scripts/test-selection-download.cjs','scripts/test-selection-filter.cjs','scripts/test-photo-sharing.cjs','scripts/test-organize-album.cjs'])
    names.extend(['scripts/test-video-playback.cjs','scripts/test-magnet-transports.py'])
    names.extend(['scripts/test-editor-album-change.cjs','scripts/test-magnet-downloads.cjs','scripts/test-subalbum-search.cjs'])
    digest=hashlib.sha256()
    for name in sorted(names):
        digest.update(name.encode()+b'\0'+(root/name).read_bytes()+b'\0')
    return digest.hexdigest()

def main():
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('--mode',choices=['binary','docker'],default='binary')
    p.add_argument('--binary',default='./bin/gallery')
    p.add_argument('--image',default='gallery:local')
    p.add_argument('--report',type=Path)
    p.add_argument('--require-media',action='store_true')
    p.add_argument('--port',type=int,default=0)
    args=p.parse_args()
    started=time.monotonic()
    source_sha256=source_fingerprint()
    if args.mode=='docker':
        image_info=json.loads(subprocess.check_output(['docker','image','inspect',args.image],text=True))[0]
        runtime_platform=image_info['Os']+'/'+image_info['Architecture']
        artifact_sha256=image_info['Id']
    else:
        runtime_platform=os.uname().sysname+'/'+os.uname().machine
        artifact_sha256=hashlib.sha256(Path(args.binary).read_bytes()).hexdigest()
    with socket.socket() as sock:sock.bind(('127.0.0.1',args.port));port=sock.getsockname()[1]
    name='gallery-smoke-'+uuid.uuid4().hex[:10]
    process=None;container_started=False;suite=None;output=None
    with tempfile.TemporaryDirectory(prefix='gallery-smoke-') as temporary:
        folder=Path(temporary);folder.chmod(0o755)
        data=folder/'data';state=folder/'state';data.mkdir(mode=0o777);state.mkdir(mode=0o777);data.chmod(0o777);state.chmod(0o777)
        (folder/'outside-secret.txt').write_bytes(b'OUTSIDE-SENTINEL');(data/'seed.txt').write_bytes(b'0123456789\n')
        (data/'.private').mkdir();(data/'.private/config.json').write_bytes(b'OUTSIDE-SENTINEL')
        (data/'sample.png').write_bytes(png());(data/'sample.pdf').write_bytes(pdf());(data/'escape-link').symlink_to('../outside-secret.txt')
        if shutil.which('ffmpeg'):
            subprocess.run(['ffmpeg','-hide_banner','-loglevel','error','-f','lavfi','-i','color=c=blue:s=320x180:d=1','-c:v','mpeg4','-y',str(data/'sample.mp4')],check=True)
        username='smoke-admin';password=secrets.token_urlsafe(24)
        configuration={'root':'/data' if args.mode=='docker' else str(data),'state_dir':'/state' if args.mode=='docker' else str(state),'listen':':8080' if args.mode=='docker' else f'127.0.0.1:{port}','username':username,'password':password,'allow_all':True,'allow_settings':True,'allow_tests':True,'allow_tasks':True,'clean_cache_allow_manual':True,'upload_max_filesize':1024*1024,'max_request_bytes':4*1024*1024,'max_extract_bytes':8*1024*1024,'max_extract_files':100,'image_resize_dimensions':320,'image_resize_dimensions_retina':480}
        config=folder/'gallery.json';config.write_text(json.dumps(configuration));config.chmod(0o644)
        log=folder/'service.log'
        try:
            if args.mode=='docker':
                subprocess.run(['docker','run','--detach','--name',name,'--read-only','--cap-drop=ALL','--security-opt=no-new-privileges','--tmpfs','/tmp:rw,noexec,nosuid,size=256m,mode=1777','--publish',f'127.0.0.1:{port}:8080','--mount',f'type=bind,src={data},dst=/data','--mount',f'type=bind,src={state},dst=/state','--mount',f'type=bind,src={config},dst=/config/gallery.json,readonly',args.image,'-config','/config/gallery.json'],check=True,stdout=subprocess.DEVNULL)
                container_started=True
                subprocess.run(['docker','exec',name,'ffmpeg','-hide_banner','-loglevel','error','-f','lavfi','-i','color=c=blue:s=320x180:d=1','-c:v','mpeg4','-y','/data/sample.mp4'],check=True)
            else:
                clean_env={k:v for k,v in os.environ.items() if not k.startswith('GALLERY_')}
                output=log.open('wb');process=subprocess.Popen([str(Path(args.binary).resolve()),'-config',str(config)],stdout=output,stderr=subprocess.STDOUT,env=clean_env)
            suite=Suite(f'http://127.0.0.1:{port}',username,password)
            deadline=time.monotonic()+40
            while True:
                try:
                    if suite.request('/healthz',auth=False)[0]==200:break
                except (OSError,urllib.error.URLError):pass
                if time.monotonic()>deadline:raise RuntimeError('Service did not become healthy')
                time.sleep(0.2)
            checks=run_checks(suite,data,args.require_media or args.mode=='docker')
            def read_service_logs():
                if container_started:
                    return subprocess.check_output(['docker','logs',name],stderr=subprocess.STDOUT,text=True,timeout=5)
                return log.read_text(errors='replace')
            safety=run_request_safety_checks(suite,read_service_logs)
            startup_validation=run_username_startup_check(suite,args,folder)
            result={'mode':args.mode,'status':'passed','checks':checks,'check_count':len(checks),'platform':os.uname().sysname+'/'+os.uname().machine,'source_sha256':source_sha256,'runtime_platform':runtime_platform,'artifact_sha256':artifact_sha256,'media_required':args.require_media or args.mode=='docker','duration_seconds':round(time.monotonic()-started,2),'timestamp_utc':time.strftime('%Y-%m-%dT%H:%M:%SZ',time.gmtime())}
            result['request_safety']=safety
            result['username_startup_validation']=startup_validation
            if args.report:args.report.parent.mkdir(parents=True,exist_ok=True);args.report.write_text(json.dumps(result,ensure_ascii=False,indent=2)+'\n')
            print(f'PASS: {len(checks)} checks ({args.mode})',flush=True)
        except Exception:
            private_values=suite.private_values if suite else [password]
            if container_started:
                diagnostic=subprocess.run(['docker','logs','--tail','50',name],stdout=subprocess.PIPE,stderr=subprocess.STDOUT,text=True,check=False).stdout
                print(safe_service_logs(diagnostic,private_values))
            elif log.exists():print(safe_service_logs(log.read_text(errors='replace')[-12000:],private_values))
            raise
        finally:
            if process:
                process.terminate()
                try:process.wait(timeout=15)
                except subprocess.TimeoutExpired:process.kill();process.wait()
            if output:output.close()
            if container_started:
                subprocess.run(['docker','exec',name,'sh','-c','chmod -R a+rwX /state /data 2>/dev/null || true'],stdout=subprocess.DEVNULL,check=False)
                subprocess.run(['docker','rm','--force',name],stdout=subprocess.DEVNULL,check=False)

if __name__=='__main__':main()
