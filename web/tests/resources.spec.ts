import {test,expect} from '@playwright/test';
import {mock} from './fixtures';
test('platform displays measured node usage and missing CPU explicitly',async({page})=>{
 await mock(page);
 await page.route('**/v1/platform/resource-usage',r=>r.fulfill({json:{nodes:[{host_id:'host-1',campaign_id:'l1',team_id:'team-a',assignment_id:'a1',generation:'0',node:'web',sample_success:true,cpu_cores:null,memory_bytes:104857600,memory_limit_bytes:805306368}]}}));
 await page.route('**/v1/platform/resources',r=>r.fulfill({json:{cpu_percent:null,memory_percent:null,sla_percent:99}}));
 await page.goto('/admin');
 await expect(page.getByRole('cell',{name:'100.0 MiB',exact:true})).toBeVisible();
 await expect(page.getByRole('cell',{name:'暂无采样',exact:true})).toBeVisible();
});
