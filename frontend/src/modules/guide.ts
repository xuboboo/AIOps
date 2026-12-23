import {auth,type Row} from '../api/platformV1'

type Guide={path:string,first:string,steps:string[],group?:string}
export const guides:Record<string,Guide>={
 asset:{path:'inventory',first:'登记服务器、数据库或应用',steps:[
  '在「资产台账」点击「登记资产」，选择所属组、类型，填写名称和地址后保存。',
  '在「业务系统」新建业务，关联已登记的资产。需要编辑已有资产时，按资产编号给组授予编辑权限。']},
 observability:{path:'instances',first:'连接监控实例，添加采集对象',steps:[
  '在「连接管理」登记监控连接并授权，再到「监控管理」添加实例。',
  '在「基础设施」选择已授权的资产和监控实例，生成采集配置。收到首批样本后在「监控概览」查看曲线。']},
 automation:{path:'templates',first:'创建标准作业并提交审核',group:'jobs',steps:[
  '从「标准作业」新建作业模板并提交，另一位有审核权限的成员确认版本。',
  '给目标资产、账号、模板以及组分配对应权限，登记运维执行节点后从工作台发起作业。在「执行记录」查看结果。']},
 delivery:{path:'projects',first:'新建项目、关联仓库与流水线',group:'pipelines',steps:[
  '在「项目与应用」创建项目，在「连接管理」配置代码源并授权，然后在「代码仓库」接入仓库。',
  '新建构建流水线并指定项目。配置构建节点和构建权限后触发构建，在「构建记录」查看步骤和制品。']},
 alert:{path:'sources',first:'新增告警来源，验证接收事件',steps:[
  '进入「外部告警接入」，点击「新增来源」。保存接收地址和一次性凭据，在告警系统中配置并发送测试事件。',
  '对来源授权管理权限，验证通过后启用。将告警规则授权给处理组，在「当前告警」确认、处理或转工单。']},
 aiops:{path:'assistant',first:'选择业务范围，分析异常原因',group:'analyze',steps:[
  '先在资产管理中登记业务及依赖。在运维助手输入问题，例如「商城最近为什么变慢了？」。',
  '核对业务、环境和时间范围后点击「确认范围并分析」。未配置模型时使用规则和可访问的证据，缺少数据会提示补充。']},
 knowledge:{path:'home',first:'建立知识库，编写和搜索文档',steps:[
  '在「知识空间」点击「新建知识库」，选择组并保存。将库的写入权限授予编辑组。',
  '进入知识库编写或导入文档，按关键词搜索。可在文档中查看版本差异。']},
 itsm:{path:'tickets',first:'提交工单，跟踪分派与处理进度',group:'apply',steps:[
  '管理员为组配置 itsm.group.configure、处理和复核权限。在「分派与通知」设置默认接收组和复核人。',
  '点击「新建工单」提交申请。处理人从待领取队列领取并提交结果，由申请人确认或退回。']},
 bastion:{path:'policies',first:'为受管主机配置访问策略',steps:[
  '先在资产台账登记服务器和关联账号，核验主机密钥并分配服务器配置、账号及策略权限。',
  '在「访问策略」点击「新建策略」。获得申请权限后从「运维访问」提交申请，按批准的范围和时段连接。']}
}
export function landing(id:string,first=false){
 if(!first)first=!auth.access.some(a=>a.permission.startsWith(id+'.')&&a.permission.endsWith('.read'))
 const entries=auth.nav.filter(n=>n.module===id)
 const entry=(first&&entries.find(n=>n.path===guides[id]?.path))||entries[0]
 return entry?'/'+id+'/'+entry.path:''
}
export function blockedPage(path:string){
 const id=path.split('/')[1]
 if(auth.user?.admin&&auth.user.admin_modules?.some(m=>m.id===id)){
  if(landing(id))return '/org/roles?tab=grants'
  return '/system?open='+id
 }
 return '/'
}
export function starter(m:Row):string[]{
 if(!guides[m.id])return []
 const permissions:string[]=m.permissions
 return permissions.filter(key=>key===m.id+'.group.'+guides[m.id].group||
   (key.endsWith('.create')&&permissions.includes(key.slice(0,-7)+'.read')))
}
