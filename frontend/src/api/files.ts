import {api,ApiError,post} from './platformV1'
export async function fileData(file:File,limit=5*1024*1024){
 if(!file.size||file.size>limit)throw new ApiError('不支持空文件或超过 '+(limit/1024/1024)+' MiB 的文件',400)
 const bytes=new Uint8Array(await file.arrayBuffer())
 let raw=''
 for(let i=0;i<bytes.length;i+=16384)raw+=String.fromCharCode(...bytes.slice(i,i+16384))
 return {name:file.name,bytes:btoa(raw)}
}
export async function uploadFile(url:string,file:File){return post(url,await fileData(file))}
export async function downloadFile(url:string){
 const a=await api(url)
 const link=document.createElement('a')
 link.download=a.name
 link.href=URL.createObjectURL(new Blob([Uint8Array.from(atob(a.bytes),c=>c.charCodeAt(0))],{type:'application/octet-stream'}));link.click()
 setTimeout(()=>URL.revokeObjectURL(link.href),3000)
}
