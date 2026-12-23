import {createApp,defineAsyncComponent} from 'vue'
import {createRouter,createWebHistory} from 'vue-router'
import {blockedPage} from './modules/guide'
import App from './App.vue'
import Overview from './platform/Overview.vue'
import Org from './platform/Org.vue'
import Settings from './platform/Settings.vue'
import Security from './platform/Security.vue'
import System from './platform/System.vue'
import Connections from './platform/Connections.vue'
import Profile from './platform/Profile.vue'
import {auth,sync,report} from './api/platformV1'
import './style.css'

const entries=import.meta.glob<{default:any}>('./modules/*/*.vue')
const router=createRouter({
 history:createWebHistory(),
 routes:[
  {path:'/',component:Overview,meta:{label:'工作台'}},
  {path:'/settings',component:Settings,meta:{label:'通用设置',admin:true}},
  ...[['company','公司'],['members','成员'],['roles','角色']].map(([page,label])=>({path:'/org/'+page,component:Org,meta:{label,admin:true}})),
  {path:'/connections',component:Connections,meta:{label:'连接管理',admin:true}},
  {path:'/security',component:Security,meta:{label:'安全与审计',admin:true}},
  {path:'/system',component:System,meta:{label:'系统管理',admin:true}},
  {path:'/profile',component:Profile,meta:{label:'个人资料'}},
  ...Object.entries(entries).map(([file,load])=>({
    path:file.slice('./modules'.length,-4),component:defineAsyncComponent(load),meta:{business:true}
  })),
  {path:'/:rest(.*)*',redirect:'/'}
 ]
})
router.beforeEach(async to=>{
 if(!auth.user)return true
 try{await sync()}catch(e){report(e);if(to.path!=='/')return '/'}
 if(to.meta.admin&&!auth.user?.admin)return '/'
 if(to.meta.business&&!auth.nav.some(n=>'/'+n.module+'/'+n.path===to.path))return blockedPage(to.path)
})
createApp(App).use(router).mount('#app')
