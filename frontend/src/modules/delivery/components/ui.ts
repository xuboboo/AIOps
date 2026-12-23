import {base,api,safe,query,type Row} from '../../../api/platformV1'
import {onMounted,ref} from 'vue'
export * from '../../../api/platformV1'
export {default as PageHeader} from '../../../components/platform/PageHeader.vue'
export {default as Empty} from '../../../components/platform/Empty.vue'
export {default as Modal} from '../../../components/platform/Modal.vue'
export {default as Pager} from '../../../components/platform/Pager.vue'
export const root=base('delivery')
export const status:Row={draft:'草稿',disabled:'已停用',active:'已启用',verifying:'待验证',frozen:'已冻结',published:'已发布',stopped:'已停止',unreported:'未上报',late:'迟到',pending:'待审批',rejected:'已驳回',queued:'等待调度',waiting:'排队中',running:'执行中',cancelling:'取消中',cancelled:'已取消',succeeded:'成功',failed:'失败',denied:'已拦截',timeout:'超时',unknown:'待现场核验',skipped:'未执行'}
export const steps:Row={pull:'拉取代码',validate:'校验输入',dependencies:'核对依赖',compile:'编译二进制',test:'检验输出',image:'构建 OCI 镜像',archive:'归档文件',wait:'等待'}
export const active=(state:string)=>['queued','waiting','running','cancelling'].includes(state)
export const label=(list:Row[],id:string)=>list.find(v=>v.id===id)?.name||id?.slice(0,8)||'—'
export function useList(path:string){
 const page=ref<Row>({page:1,total:0,items:[]}),filter=ref<Row>({q:'',state:''}),error=ref(false)
 let seq=0
 async function load(n=1){
  const ticket=++seq
  const ok=await safe(async()=>{
   const result=await api(root+path+'?'+query({...filter.value,page:n,page_size:12}))
   if(seq===ticket)page.value=result
  })
  if(seq===ticket)error.value=!ok
 }
 onMounted(()=>load())
 return {page,filter,load,error}
}
