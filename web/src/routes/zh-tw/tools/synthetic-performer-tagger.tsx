/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { createFileRoute } from '@tanstack/react-router'
import { lazy, Suspense } from 'react'

// fork: public compliance tagger page (zh-TW).
const ComplianceTaggerPage = lazy(() =>
  import('@/features/omnimux-landing/desktop/tools/compliance-tagger-page').then(
    (m) => ({
      default: m.ComplianceTaggerPage,
    })
  )
)

function ZhTwComplianceTaggerRoute() {
  return (
    <Suspense fallback={<div className='min-h-screen bg-[#0C0B11]' />}>
      <ComplianceTaggerPage locale='zh-TW' />
    </Suspense>
  )
}

export const Route = createFileRoute('/zh-tw/tools/synthetic-performer-tagger')(
  {
    component: ZhTwComplianceTaggerRoute,
  }
)
