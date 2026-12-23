export const phases:Record<string,string>={dispatch:'调度',pull:'拉取代码',validate:'校验输入',dependencies:'核对依赖',compile:'编译',test:'测试',image:'构建镜像',archive:'归档',wait:'等待',inspection:'例行巡检',diagnosis:'故障排查',verification:'变更验证'}
export const states:Record<string,string>={succeeded:'成功',failed:'失败',denied:'已拦截',timeout:'超时',unknown:'结果待核验',partial:'部分完成'}
export const categories:Record<string,string>={policy:'策略校验',code:'编译或测试',environment:'执行环境',artifact:'制品',permission:'权限',uncertain:'结果待核验',execution:'执行异常',completed:'检查通过',check:'检查未通过'}
