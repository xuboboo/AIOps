import {ref} from 'vue'
import {auth,api,base,type Row} from '../api/platformV1'

export const focusResource=ref<Row>()
export const resourceLabels:Record<string,string>={
 group:'组本身',connection:'平台连接',server:'服务器',application:'应用',middleware:'中间件',database:'数据库',business:'业务系统',
 collection:'资源集合',account:'关联账号',environment:'环境',project:'代码项目',repository:'代码仓库',pipeline:'构建流水线',
 release:'发布申请',ota:'OTA 项目',terminal:'升级终端',source:'告警来源',rule:'告警规则',template:'作业模板',
 library:'知识库',monitor:'监控对象',instance:'监控实例',probe:'探测目标',policy:'访问策略'
}
export const actionLabels:Record<string,string>={
 read:'查看',update:'编辑',edit:'编辑',manage:'管理',delete:'删除',transfer:'移交',apply:'申请',create:'提交新建申请',configure:'配置',
 execute:'执行',run:'运行作业',disable:'停用',approve:'审批',review:'审核',use:'使用',resolve:'解析连接',probe:'测试连接',write:'写入',
 download:'下载',upload:'上传',publish:'发布',release:'发布到主机',build:'发起构建',cancel:'取消',retry:'重试',rollback:'回滚',log:'查看日志',
 respond:'处置告警',ticket:'转工单',analyze:'分析',stats:'查看统计',evaluate:'评估',settings:'查看设置',feedback:'提交反馈',model:'配置模型引用',
 handle:'处理工单',pipelines:'查看流水线',history:'查看历史',notify:'配置通知',connect:'连接',command:'执行受限命令',list:'列出目录',playback:'回放',
 audit:'审计',terminate:'终止会话',collect:'采集',gpu:'查看 GPU 指标',discover:'发现对象',usage:'查看用量',cost:'查看费用',clean:'清理',
 artifacts:'查看制品',supervise:'干预作业',jobs:'查看作业',check:'检查升级',manifest:'获取清单',report:'上报状态',reports:'查看上报'
}
const byPage:Record<string,string>={
 inventory:'server',business:'business',collections:'collection',accounts:'account',environments:'environment',home:'library',
 overview:'monitor',infrastructure:'monitor',availability:'probe',instances:'instance',models:'instance',
 templates:'template',workbench:'template',jobs:'group',approvals:'template',projects:'project',repositories:'repository',pipelines:'pipeline',builds:'pipeline',
 artifacts:'project',releases:'release',ota:'ota',sources:'source',rules:'rule',incidents:'rule',history:'rule',
 policies:'policy',access:'server',requests:'server',sessions:'server',audit:'server',commands:'server',bastion:'server'
}
export function defaultType(page:string){return byPage[page]||'group'}
export function selectResource(row:Row){focusResource.value={id:row.id,kind:row.kind,group_id:row.group_id,name:row.name}}

// Names come only from the same authorized list endpoints as the business pages.
// The administrative index supplies opaque identifiers, never hidden names.
export async function namedResources(mod:string,kind:string){
 if(!auth.nav.some(n=>n.module===mod)||kind==='terminal')return []
 const specials:Record<string,string>={business:'businesses',policy:'policies',library:'libraries',repository:'repositories',ota:'ota'}
 const path=base(mod)+(specials[kind]||kind+'s')
 const items:Row[]=[]
 for(let page=1;page<=10;page++){
  const result=await api(path+'?page_size=100&page='+page)
  if(!Array.isArray(result.items))break
  items.push(...result.items)
  if(!result.items.length||!result.total||items.length>=result.total)break
 }
 return items
}
