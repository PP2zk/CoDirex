import ctypes as c,ssl,struct
from pathlib import Path
fn=c.CDLL(str(Path('check.dll').resolve())).check
def probe(raw):
 out=c.create_string_buffer(256)
 return fn(raw,len(raw),out),out.value
for version in (ssl.TLSVersion.TLSv1_2,ssl.TLSVersion.TLSv1_3):
 for name in (None,'chatgpt.com','test-a.example.org'):
  ctx=ssl.create_default_context()
  ctx.maximum_version=version
  buf=ssl.MemoryBIO()
  tls=ctx.wrap_bio(ssl.MemoryBIO(),buf,server_hostname=name)
  try: tls.do_handshake()
  except ssl.SSLWantReadError:pass
  raw=buf.read()
  want=(1,name.encode()) if name else (0,b'')
  assert probe(raw)==want
  assert all(probe(raw[:i])[0]==-1 for i in range(len(raw)))
  rec=lambda data:raw[:3]+struct.pack('!H',len(data))+data
  for i in range(6,len(raw)):
   assert probe(rec(raw[5:i])+rec(raw[i:]))==want
  if name: assert probe(raw.replace(name.encode(),b'!'*len(name)))[0]==0
  print(version.name,name,len(raw),'pass')
assert probe(b'GET /')[0]==0 and probe(b'\x16\x03\x03\xff\xff')[0]==0
