export default {
  title: 'Canvas',
  description:
    'Lets teachers place activities with their course files in Canvas, and any LMS that speaks LTI 1.3, from which students land in a workspace.',
  tabs: { canvas: 'Canvas' },
  nav: { canvas: 'Canvas' },
  platform: 'LMS',
  files: 'Course files',
  filesOn: 'Teachers pick them',
  filesOff: 'No developer key',
  registered: 'Registered',
  register: 'Register with an LMS',
  registerHint:
    'In Canvas, an administrator opens Admin → Developer Keys → + Developer Key → LTI Registration, pastes this link, and turns the new key on. The link works once, within an hour.',
  byHand: 'An LMS without dynamic registration takes these instead:',
  loginURL: 'Login URL',
  launchURL: 'Launch URL',
  jwksURL: 'Public keys',
  none: 'No LMS registered',
  noneBody: 'Register the platform with Canvas, or another LMS that speaks LTI 1.3.',
  edit: 'LMS settings',
  apiClientID: 'Developer key for files (client id)',
  apiHint:
    'A developer key of the LMS’s REST API, whose redirect URI is {console}/v1/canvas/oauth/callback: teachers pick course files with it.',
  apiClientSecret: 'Its secret',
  secretKeepHint:
    'A secret is saved. Leave unchanged to keep it, or enter a new value to replace it.',
  callbackTitle: 'OAuth callback URL',
  callbackHint:
    'Use this redirect URI when creating a REST API developer key in the LMS so teachers can pick course files.',
  externalUnset: 'External URL is not configured; using this address as a fallback.',
  configureExternalURL: 'Configure external URL',
  saved: 'Saved.',
  removed: '{title} is removed.',
  removeTitle: 'Remove {title}?',
  removeBody: 'Bound teams and workspaces stay; links from this LMS stop working.',
  connectTitle: 'Connect your {platform} account',
  connectedTitle: 'Connected',
  connectWho: '{person} ({email}) opened IDEKube from {course}.',
  connectBody:
    'Connect them to your IDEKube account {username}? Their launches from the LMS then bring you to the course here. A connection does not sign anyone in; you can remove it from your profile.',
  connectedElsewhere:
    'They are connected to another IDEKube account, not {username}. Sign in as that account, or disconnect them in its profile.',
  connectedPlacing: 'Go back to {platform} to place the activity.',
  connect: 'Connect and continue',
  connectedNow: 'Connected.',
  switchAccount: 'Sign in as someone else',
  pickerConnect:
    'To place activities, {person} connects an IDEKube account first, in a window where you sign in to IDEKube.',
  connectAccount: 'Connect an IDEKube account',
  connections: 'LMS connections',
  connectionsHint:
    'Who you are on an LMS, connected to this account: launches from it bring you to your courses here. They never sign you in.',
  noConnections: 'Nothing is connected. You connect the first time you open IDEKube from an LMS.',
  connectedOn: 'connected {date}',
  disconnect: 'Disconnect',
  disconnected: 'Disconnected.',
  disconnectTitle: 'Disconnect {person} of {platform}?',
  disconnectBody:
    'You stay in the teams you joined, and IDEKube no longer reads your course files there. The next launch asks you to connect again.',
  placeTitle: 'Place an IDEKube activity',
  placeHint: 'Students of {course} who open it start a workspace with what you choose here.',
  activityTitle: 'Title',
  courseTeam: 'Course team',
  courseTeamHint:
    'Optional. Students who choose to join this shared team share its quota; leave unbound if students use only their own teams.',
  noCourseTeam: 'No bound team (students use their own teams)',
  courseTeamSaved: 'Course team updated.',
  workspaceTeam: 'Team',
  teamCourseJoin: '{name} (course team · join and share quota)',
  teamCourse: '{name} (course team)',
  teamPersonal: '{name} (personal team)',
  workspaceTeamJoinHint:
    'Starting joins the course team and shares its quota; the course’s teachers can see and help in the workspace.',
  workspaceTeamCourseHint:
    'Uses the course team’s shared quota; the course’s teachers can see and help in the workspace.',
  workspaceTeamOwnHint: 'Uses this team’s own quota without joining the course team.',
  allow: 'Allow access to course files',
  reauthorize: 'Re-authorize access',
  allowHint: 'To give the activity course files, allow IDEKube to read them on your behalf.',
  popupBlocked: 'Your browser blocked the pop-up window. Open it directly instead.',
  openWindow: 'Open window',
  noTemplates:
    'No published templates are available. Ask an administrator to publish a template before placing an activity.',
  filesUnset: 'An administrator has not given IDEKube a developer key for course files.',
  noFiles: 'The course has no files.',
  chosenFiles: '{n} files chosen, {size}',
  place: 'Add to the course',
  placeFailed: 'The activity cannot be placed',
  openFailed: 'The activity cannot be opened',
  taking: 'Being taken from the course…',
  takingFailed: 'Taking them failed',
  filesTaken: '{n} files',
  noTeams:
    'You do not have a team that can create workspaces for this activity. Ask your teacher to bind a course team, or ask an administrator for access.',
  workspaceFailed: 'This workspace could not start. Check its details or try again.',
  workspaceDetails: 'Workspace details',
  start: 'Start my workspace',
  openWorkspace: 'Open workspace',
  sync: 'Take the files again',
  syncing: 'The files are being taken again; workspaces that have them keep theirs.',
  filesWhere:
    'The files are put in your home directory, under the course’s and the activity’s names, when the workspace first starts.',
  errors: {
    canvas_not_connected: 'Connect an IDEKube account first.',
    canvas_connected_elsewhere: 'This person of the LMS is connected to another IDEKube account.',
    lms_unauthorized: 'Allow IDEKube to read your files on the LMS again.',
    lms_api_unset: 'IDEKube has no developer key for the LMS’s course files.',
    lms_failed: 'The LMS did not answer as expected. Try again later.',
    activity_workspace_exists: 'You already have a workspace for this activity.',
    activity_template_gone:
      'The activity’s template was deleted. Ask the teacher to place it again.',
    lms_course_unknown:
      'The LMS did not say which course this is. Launch IDEKube from the course again.',
    lti_message: 'IDEKube does not handle this kind of launch.',
    lti_refused: 'The LMS refused the launch: {message}',
    lti_state:
      'Your browser did not keep the launch. Allow cookies for IDEKube, or open the activity in a new tab.',
    lti_token: 'The launch from the LMS could not be verified. Launch the activity again.',
  },
  audit: {
    connect: 'Connected a person of an LMS',
    disconnect: 'Disconnected a person of an LMS',
    register: 'Registered with an LMS',
    update: 'Changed an LMS registration',
    unregister: 'Unregistered from an LMS',
    course: 'Updated a course team binding',
    place: 'Placed an activity',
  },
  settings: {
    sections: {
      canvas: 'Canvas',
    },
    fields: {
      canvas: {
        max_files_mb: 'Course files of an activity at most',
        allow_private_networks: 'Allow private LMS networks',
      },
    },
    hints: {
      canvas: {
        allow_private_networks:
          'Allow outbound LMS requests to private or loopback addresses (for self-hosted Canvas instances on internal networks).',
      },
    },
  },
}
