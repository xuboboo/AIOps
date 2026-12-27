import { reactive, ref } from 'vue'
export type Row = Record<string,any>
export type Page<T=Row> = {items:T[],total:number,page:number,page_size:number}
export type Entry = {module:string,module_label:string,path:string,label:string}
export type User = {
  id:string,username:string,display_name:string,admin:boolean,groups:Row[],company:Row,
  contact:string,prefs:Row,admin_modules?:Row[],must_change_password?:boolean,settings:{body:Row,version:number}
}
export const auth = reactive({
  user:null as User|null, nav:[] as Entry[], access:[] as Row[],
  site:{} as Row, checking:true, mustChange:false
})
export const toast=ref<{kind:string,text:string,trace?:string}|null>(null)
let timer=0
export function notify(text:string,kind='ok',trace?:string){
  clearTimeout(timer)
  toast.value={text,kind,trace}
  timer=window.setTimeout(()=>toast.value=null,kind==='ok'?3500:9000)
}
export class ApiError extends Error{
  constructor(message:string,public status:number,public trace?:string){super(message)}
}
export function report(error:unknown){
  if(error instanceof ApiError){notify(error.message,'error',error.trace)}
  else notify('请求未完成，请检查连接后重试','error')
}
let access=''
let renewal:Promise<boolean>|undefined
export function clearSession(){
 access='';auth.user=null;auth.nav=[];auth.access=[];auth.mustChange=false
}
// crypto.randomUUID exists only in secure contexts. V1.1 defaults to plain HTTP
// on non-localhost origins, so generate a standards-shaped key without it.
export function newId(){
 const c=globalThis.crypto as Crypto|undefined
 if(c&&typeof c.randomUUID==='function')return c.randomUUID()
 const bytes=new Uint8Array(16)
 if(c&&typeof c.getRandomValues==='function')c.getRandomValues(bytes)
 else for(let i=0;i<bytes.length;i++)bytes[i]=Math.floor(Math.random()*256)
 bytes[6]=(bytes[6]&0x0f)|0x40;bytes[8]=(bytes[8]&0x3f)|0x80
 const h=Array.from(bytes,b=>b.toString(16).padStart(2,'0')).join('')
 return h.slice(0,8)+'-'+h.slice(8,12)+'-'+h.slice(12,16)+'-'+h.slice(16,20)+'-'+h.slice(20)
}
async function refresh(){
  if(!renewal){
    renewal=fetch('/api/v1/auth/refresh',{method:'POST',credentials:'same-origin',cache:'no-store'})
    .then(async res=>{
      if(!res.ok){clearSession();return false}
      const data=await res.json()
      access=data.access_token;auth.mustChange=!!data.must_change_password;return true
    }).finally(()=>{renewal=undefined})
  }
  return renewal
}
export async function api<T=any>(path:string,method='GET',data?:unknown,key?:string):Promise<T>{
  const dest=path.startsWith('/')?path:'/api/v1/'+path
  if(!dest.startsWith('/api/')||dest.includes('..'))throw new Error('invalid API path')
  const send=async()=>{
    const headers:Record<string,string>={'Content-Type':'application/json'}
    if(access)headers.Authorization='Bearer '+access
    if(method!=='GET')headers['Idempotency-Key']=key ||= newId()
    return fetch(dest,{method,headers,credentials:'same-origin',cache:'no-store',
      body:data==null?undefined:JSON.stringify(data),signal:AbortSignal.timeout(30000)})
  }
  let res=await send()
  if(res.status===401&&access&&!dest.includes('/auth/')&&await refresh())res=await send()
  if(res.status===204)return undefined as T
  const value=await res.json().catch(()=>({}))
  if(!res.ok)throw new ApiError(value.message||'请求失败，请检查服务状态',res.status,value.request_id||res.headers.get('X-Request-ID'))
  return value
}
export const post=<T=any>(p:string,val?:unknown,key?:string)=>api<T>(p,'POST',val,key)
export const put=<T=any>(p:string,val?:unknown)=>api<T>(p,'PUT',val)
export const remove=(p:string)=>api(p,'DELETE')
export const base=(name:string)=>'/api/'+name+'/v1/'
export function can(permission:string,id?:string){
  return auth.access.some(a=>a.permission===permission && (!id || a.resource_id===id))
}
export function createGroups(perm:string){
  return (auth.user?.groups||[]).filter(g=>can(perm,g.id))
}
export const stamp=(s?:string)=>s?new Date(s).toLocaleString('zh-CN',{hour12:false,timeZone:auth.user?.company.timezone||'Asia/Shanghai'}):'—'
export const short=(s?:string)=>s?.slice(0,8)||'—'
export const query=(p:Row)=>new URLSearchParams(Object.entries(p).filter(([,v])=>v!==undefined&&v!==null&&v!=='').map(([k,v])=>[k,String(v)])).toString()
export async function all<T=Row>(path:string){
  const data:T[]=[]
  let page=1
  for(;;){
    const result=await api<Page<T>>(path+(path.includes('?')?'&':'?')+query({page:page++,page_size:100}))
    data.push(...result.items)
    if(!result.items.length||data.length>=result.total)return data
  }
}
export async function sync(){
  const [me,nav,permissions]=await Promise.all([api<User>('me'),api<Entry[]>('navigation'),api<Row[]>('access')])
  auth.user=me;auth.nav=nav;auth.access=permissions
  auth.mustChange=!!me.must_change_password
  document.title=me.settings.body.title+' · 智能运维平台'
  document.documentElement.dataset.density=me.prefs.density||'normal'
  document.documentElement.dataset.theme=me.prefs.theme||'light'
}
export async function login(username:string,password:string){
  const result=await post('auth/login',{username,password})
  access=result.access_token
  if(result.must_change_password){
    auth.user=await api<User>('me');auth.nav=[];auth.access=[];auth.mustChange=true
    return
  }
  await sync()
}
export async function changeInitialPassword(current:string,password:string){
  const username=auth.user?.username
  if(!username)throw new Error('会话已失效，请重新登录')
  await put('me/password',{current,password})
  clearSession()
  await login(username,password)
}
export async function logout(){
  try{await post('auth/logout')}finally{clearSession()}
}
export async function bootstrap(){
  try{
    auth.site=await api('auth/options')
    document.title=(auth.site.title||'AIOps')+' · 智能运维平台'
    if(auth.site.favicon)document.querySelector<HTMLLinkElement>('link[rel=icon]')!.href=auth.site.favicon
    if(auth.site.renewable&&await refresh()){
      if(auth.mustChange)auth.user=await api<User>('me')
      else await sync()
    }
  }catch(err){report(err)}finally{auth.checking=false}
}
export async function safe(task:()=>Promise<void>,message?:string){
  try{await task();if(message)notify(message);return true}catch(err){report(err);return false}
}
export function saveFile(name:string,text:string,type='text/plain'){
  const link=document.createElement('a')
  link.href=URL.createObjectURL(new Blob([text],{type}));link.download=name;link.click()
  setTimeout(()=>URL.revokeObjectURL(link.href),500)
}
export async function copy(value:string){
  try{await navigator.clipboard.writeText(value);notify('已复制')}catch{notify('浏览器拒绝访问剪贴板，请手动复制','error')}
}
