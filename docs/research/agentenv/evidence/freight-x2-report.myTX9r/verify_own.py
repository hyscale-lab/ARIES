import json,re,difflib
from pathlib import Path
from html.parser import HTMLParser
p=Path('/tmp/opencode/freight-x2-report.myTX9r'); new=Path('/home/user/ntu/AgentENV/freight-no-deadline-report.md').read_text(); old=(p/'freight-no-deadline-report.before-own-column.md').read_text()
class P(HTMLParser):
 def __init__(self):super().__init__();self.rows=[];self.row=[];self.cell=None
 def handle_starttag(self,t,a):
  if t=='tr':self.row=[]
  if t in ('td','th'):self.cell=''
 def handle_endtag(self,t):
  if t in ('td','th') and self.cell is not None:self.row.append(self.cell);self.cell=None
  if t=='tr' and self.row:self.rows.append(self.row)
 def handle_data(self,d):
  if self.cell is not None:self.cell+=d

def rows(text):
 q=P();q.feed(text);return [r for r in q.rows if len(r)>=4 and r[0].startswith('Call')]
nr,orr=rows(new),rows(old)
print('rows',len(nr),len(orr),'unchanged old cols',all([a[0],a[1],a[2],a[4]]==[b[0],b[1],b[2],b[3]] for a,b in zip(nr,orr)))
LINE=re.compile(r'^(\d+)\s+(\d+\.\d+)\s+(.*)');CALL=re.compile(r'^([A-Za-z0-9_]+)\((.*)');RES=re.compile(r'^<\.\.\. ([A-Za-z0-9_]+) resumed>\s?(.*)')
def parse(path):
 out=[];pending={}
 for line in path.read_text().splitlines():
  m=LINE.match(line)
  if not m:continue
  pid=int(m[1]);body=m[3];r=RES.match(body)
  if r:
   ent=pending.pop(pid,None)
   if ent is None or not ent.startswith(r[1]+'('):raise Exception(('resume',path,pid))
   body=ent+r[2]
  c=CALL.match(body)
  if not c:continue
  if body.endswith(' <unfinished ...>'):
   pending[pid]=body[:-len(' <unfinished ...>')];continue
  out.append((pid,c[1],c[2]))
 if pending:raise Exception(('pending',path,pending))
 return out
split=json.loads((p/'syscall-split.json').read_text());prog=json.loads((p/'syscall-program.json').read_text());joined=json.loads((p/'execute-joined.json').read_text())
for j,(s,o,row) in enumerate(zip(split,prog,nr),1):
 if o.get('own_names') is None:continue
 names=re.findall(r'<code>([^<]+)</code>',row[3]); nameset=set(names); own=set(o['own_names']);cmd=set(s['command_names']);whole=set(s['startup_names'])|cmd
 raw=next(x['trace']['file'] for x in joined if x['call']['sequence']==j);recs=parse(p/'execute-traces'/raw)
 print(j,'records',len(recs),'program',len(own),o['own_records'],'display',len(names),'names match',nameset==own,'hierarchy',own<=cmd<=whole)
for i in [7,11]:print('call',i+1,'unavailable columns',nr[i][1:4])
for i,(a,b) in enumerate(zip(nr,orr),1):
 if i in (8,12):continue
 c=re.findall(r'<code>([^<]+)</code>',a[3]);print('call',i,'program',len(c),'records expected',prog[i-1].get('own_records'))
# diff only explanatory para
oldp=re.search(r'Rows are replay calls.*?(?=\n\nThe verdict)',old,re.S).group();newp=re.search(r'Rows are replay calls.*?(?=\n\nThe verdict)',new,re.S).group()
print('PARA_DIFF',repr(oldp[-400:]),repr(newp[-800:]))
# Own derivation from raw records, independently of syscall-program.json.
HELP={'/usr/bin/id','/usr/bin/run-parts'}; MASK={'rt_sigprocmask','rt_sigaction','rt_sigreturn'}
def own_from_raw(recs):
 execs=[(i,p,t.split(',')[0].strip('"')) for i,(p,n,t) in enumerate(recs) if n=='execve']
 main=execs[0][1]; assert execs[0][2]=='/bin/bash'
 close=[i for i,(pid,n,t) in enumerate(recs) if pid==main and n=='close' and t.startswith('3</root/.bashrc>')]
 assert len(close)==1
 cut=close[0]+1
 while cut<len(recs) and recs[cut][0]==main and recs[cut][1] in MASK:cut+=1
 latest={}; current=[]
 for i,(pid,n,t) in enumerate(recs):
  if i<cut:continue
  if n=='execve':
   prog=t.split(',')[0].strip('"');latest[pid]=[prog,[]]
  elif pid in latest:latest[pid][1].append((n,t))
 names=set(); count=0
 for prog,seg in latest.values():
  if prog in HELP:continue
  fd=size=addr=None; end=None
  for i,(n,t) in enumerate(seg):
   if n=='openat' and '/etc/ld.so.cache' in t and '= ' in t:
    m=re.search(r'= (\d+)<',t); fd=m.group(1) if m else None
   elif fd and n=='mmap' and t.startswith('NULL, ') and t.split(',')[3].strip()=='MAP_PRIVATE' and t.split(',')[4].strip().startswith(fd+'<'):
    size=t.split(',')[1].strip();m=re.search(r'= (0x[0-9a-f]+)$',t);addr=m.group(1) if m else None
   elif addr and n=='munmap' and t.startswith(addr+', '+size):end=i;break
  tail=seg[end+1:] if end is not None else seg
  for n,t in tail:
   if n in {'getrandom','brk'} or 'locale-archive' in t or '/gconv/' in t:continue
   names.add(n);count+=1
 return names,count
for j,(s,o,row) in enumerate(zip(split,prog,nr),1):
 if o.get('own_names') is None:continue
 raw=next(x['trace']['file'] for x in joined if x['call']['sequence']==j); derived,n=own_from_raw(parse(p/'execute-traces'/raw))
 # parse column 4 directly from td markup by finding fourth cell
 tr=re.search(r'<tr>(.*?)</tr>',new[new.index(f'<strong>Call {j} ·'):],re.S).group(1)
 tds=re.findall(r'<td>(.*?)</td>',tr,re.S); shown=set(re.findall(r'<code>([^<]+)</code>',tds[3]))
 print('OWN',j,'derived',len(derived),n,'json',len(o['own_names']),o['own_records'],'column',len(shown),'match',derived==set(o['own_names'])==shown,n==o['own_records'])
