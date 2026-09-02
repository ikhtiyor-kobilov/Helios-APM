import { Link, useLocation } from 'react-router'

import { PageHeader, Panel } from '../ui/primitives'

export function NotFound() {
  const { pathname, search } = useLocation()

  return (
    <>
      <PageHeader title="No such view" />
      <Panel>
        <p>
          <code>{pathname}</code> is not part of the console.
        </p>
        <p>
          <Link to={{ pathname: '/', search }}>Back to the service list</Link>
        </p>
      </Panel>
    </>
  )
}
