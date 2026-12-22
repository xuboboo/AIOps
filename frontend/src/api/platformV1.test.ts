import {test,expect} from 'vitest'
import {auth,can,createGroups,query} from './platformV1'
test('exact group and action required',()=>{
  auth.user={id:'u',admin:false,username:'reader',display_name:'Reader',groups:[{id:'alpha'},{id:'beta'}],contact:'',settings:{body:{},version:1},company:{},prefs:{}}
  auth.access=[{permission:'sample.host.create',resource_id:'alpha'},{permission:'sample.host.read',resource_id:'beta'}]
  expect(createGroups('sample.host.create')).toEqual([{id:'alpha'}])
  expect(can('sample.host.update','alpha')).toBe(false)
  expect(can('sample.host.create','beta')).toBe(false)
})
test('query preserves zero, escapes separators',()=>{
 expect(query({name:'a&b',page:0,q:undefined})).toBe('name=a%26b&page=0')
})
